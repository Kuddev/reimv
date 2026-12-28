// Package rangezip streams selected ZIP64 entries over HTTP byte ranges.
package rangezip

import (
	"archive/zip"
	"bufio"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

// ErrRangeUnsupported indicates the remote HTTP endpoint does not advertise
// byte-range downloads; callers should fall back to full archive fetch.
var ErrRangeUnsupported = errors.New("远端服务器不支持 HTTP Range 断点分片读取")

const (
	remoteZIPTailPrefetch = 256 << 10 // covers typical ZIP/ZIP64 EOCD + Central Directory
	remoteZIPWindowBytes  = 2 << 20
)

// Open binds subsequent range requests to the size and validator from HEAD.
// A pinned archive requires a strong ETag on HEAD and every partial response.
func Open(ctx context.Context, client *http.Client, rawURL string, pinned bool) (*Source, error) {
	if client == nil {
		client = http.DefaultClient
	}
	src := &Source{ctx: ctx, client: client, url: rawURL, pinned: pinned, requests: new(atomic.Int64)}
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err := src.probe(ctx)
		if err == nil {
			break
		}
		if err := waitRetry(ctx, attempt, err); err != nil {
			return nil, fmt.Errorf("HEAD %s 尝试 %d/%d：%w", safeURL(rawURL), attempt, maxAttempts, err)
		}
	}
	if err := src.prefetchTail(ctx); err != nil {
		return nil, err
	}
	return src, nil
}

func (r *Source) probe(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, r.url, nil)
	if err != nil {
		return errors.New("远端 ZIP URL 无效")
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := r.client.Do(req)
	if err != nil {
		return transportFailure(err)
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("返回 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength <= 0 || r.pinned && resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity" {
		return ErrRangeUnsupported
	}
	if !strings.Contains(strings.ToLower(resp.Header.Get("Accept-Ranges")), "bytes") {
		return ErrRangeUnsupported
	}
	r.size, r.etag = resp.ContentLength, resp.Header.Get("ETag")
	if len(resp.Header.Values("ETag")) > 1 || r.pinned && !r.CanResume() {
		return errors.New("远端 ZIP 缺少唯一的强 ETag")
	}
	return nil
}

func (r *Source) Size() int64     { return r.size }
func (r *Source) ETag() string    { return r.etag }
func (r *Source) URL() string     { return r.url }
func (r *Source) Requests() int64 { return r.requests.Load() }
func (r *Source) CanResume() bool { return strongETag(r.etag) }

// WithContext shares the immutable directory tail and request counter.
func (r Source) WithContext(ctx context.Context) *Source {
	r.ctx = ctx
	r.windows = nil
	return &r
}

// EnableWindows configures small-entry read-ahead before starting workers.
func (r *Source) EnableWindows(workers int) {
	r.windows = make([]rangeWindow, min(max(workers, 0), 8))
}

func strongETag(tag string) bool {
	return len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' && !strings.ContainsAny(tag[1:len(tag)-1], "\" \t\r\n")
}

type Source struct {
	pinned    bool
	ctx       context.Context
	client    *http.Client
	url       string
	size      int64
	etag      string
	tailStart int64
	tailData  []byte
	requests  *atomic.Int64
	windows   []rangeWindow
}

type rangeWindow struct {
	sync.Mutex
	start int64
	data  []byte
}

// Bound both cached memory and concurrent fills to one window per worker.
func (r *Source) readWindows(dst []byte, off int64) error {
	for len(dst) > 0 {
		page := off / remoteZIPWindowBytes
		start := page * remoteZIPWindowBytes
		w := &r.windows[page%int64(len(r.windows))]
		w.Lock()
		if w.start != start || len(w.data) == 0 {
			length := min(int64(remoteZIPWindowBytes), r.size-start)
			if cap(w.data) < int(length) {
				w.data = make([]byte, length)
			}
			w.data = w.data[:length]
			if err := r.fetchRange(r.ctx, start, w.data); err != nil {
				w.data = nil
				w.Unlock()
				return err
			}
			w.start = start
		}
		n := copy(dst, w.data[off-start:])
		w.Unlock()
		dst = dst[n:]
		off += int64(n)
	}
	return nil
}

func (r *Source) prefetchTail(ctx context.Context) error {
	length := min(r.size, int64(remoteZIPTailPrefetch))
	start := r.size - length
	buf := make([]byte, length)
	if err := r.fetchRange(ctx, start, buf); err != nil {
		return err
	}
	r.tailStart = start
	r.tailData = buf
	return nil
}

func (r *Source) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= r.size {
		return 0, io.EOF
	}
	want := len(p)
	if int64(want) > r.size-off {
		want = int(r.size - off)
	}
	if len(r.tailData) > 0 && off >= r.tailStart && off+int64(want) <= r.size {
		copy(p[:want], r.tailData[off-r.tailStart:off-r.tailStart+int64(want)])
		if want < len(p) {
			return want, io.EOF
		}
		return want, nil
	}
	var err error
	if len(r.windows) > 0 && want <= remoteZIPWindowBytes {
		err = r.readWindows(p[:want], off)
	} else {
		err = r.fetchRange(r.ctx, off, p[:want])
	}
	if err != nil {
		return 0, err
	}
	if want < len(p) {
		return want, io.EOF
	}
	return want, nil
}

// archive/zip normally gives flate a SectionReader, translating its 4 KiB
// reads into individual GETs. Stream that exact section instead, keeping
// archive/zip in charge of headers, data descriptors, lengths and checksums.
func (r *Source) Archive() (*zip.Reader, error) {
	zr, err := zip.NewReader(r, r.size)
	if err != nil {
		return nil, err
	}
	r.StreamEntries(zr)
	return zr, nil
}

// StreamEntries also supports callers that bound directory reads with their own ReaderAt.
func (r *Source) StreamEntries(zr *zip.Reader) {
	for _, method := range []uint16{zip.Deflate, zip.Store} {
		zr.RegisterDecompressor(method, func(src io.Reader) io.ReadCloser {
			if section, ok := src.(*io.SectionReader); ok {
				_, offset, size := section.Outer()
				if size > 0 && offset < r.tailStart && (len(r.windows) == 0 || size > remoteZIPWindowBytes) {
					stream, err := r.openRange(r.ctx, offset, size)
					if err != nil {
						return io.NopCloser(errorReader{err})
					}
					if method == zip.Store {
						return stream
					}
					limit := &io.LimitedReader{R: stream, N: size}
					buf := bufio.NewReaderSize(limit, 64<<10)
					return &remoteInflater{ReadCloser: flate.NewReader(buf), body: stream, compressed: limit, buffer: buf}
				}
			}
			if method == zip.Store {
				return io.NopCloser(src)
			}
			return flate.NewReader(bufio.NewReaderSize(src, 64<<10))
		})
	}
}

type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }

type remoteInflater struct {
	io.ReadCloser
	body       io.ReadCloser
	compressed *io.LimitedReader
	buffer     *bufio.Reader
}

func (i *remoteInflater) Read(p []byte) (int, error) {
	n, err := i.ReadCloser.Read(p)
	if err == io.EOF && i.body != nil {
		// ZIP may request the data descriptor before calling Close. Free
		// this connection first, including on single-connection transports.
		if i.compressed.N != 0 || i.buffer.Buffered() != 0 {
			err = zip.ErrFormat
		}
		_ = i.body.Close()
		i.body = nil
	}
	return n, err
}

func (i *remoteInflater) Close() error {
	if i.body != nil {
		_ = i.body.Close()
	}
	return i.ReadCloser.Close()
}

func (r *Source) openRange(ctx context.Context, off, length int64) (*rangeStream, error) {
	if off < 0 || length <= 0 || length > r.size-off {
		return nil, zip.ErrFormat
	}
	return &rangeStream{source: r, ctx: ctx, start: off, length: length}, nil
}

func (r *Source) requestRange(ctx context.Context, off, length int64) (io.ReadCloser, error) {
	end := off + length - 1
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, errors.New("远端 ZIP URL 无效")
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, end))
	if r.CanResume() {
		req.Header.Set("If-Match", r.etag)
	}
	r.requests.Add(1)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, transportFailure(err)
	}
	tag := resp.Header.Get("ETag")
	switch {
	case resp.StatusCode == http.StatusPreconditionFailed:
		err = errors.New("远端归档 ETag 已变化 (HTTP 412)")
	case resp.StatusCode == http.StatusOK:
		err = ErrRangeUnsupported
	case resp.StatusCode != http.StatusPartialContent:
		err = fmt.Errorf("远端归档返回 HTTP %d", resp.StatusCode)
	case len(resp.Header.Values("ETag")) > 1 || r.etag != "" && (r.CanResume() || tag != "") && tag != r.etag:
		err = errors.New("远端归档 ETag 缺失或已变化，中止分片读取")
	case len(resp.Header.Values("Content-Range")) != 1 || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", off, end, r.size) ||
		(r.pinned || resp.ContentLength >= 0) && resp.ContentLength != length ||
		len(resp.Header.Values("Content-Encoding")) > 1 || resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity":
		err = errors.New("远端归档返回的 Content-Range、长度或编码与请求不符")
	default:
		return resp.Body, nil
	}
	resp.Body.Close()
	return nil, err
}

func (r *Source) fetchRange(ctx context.Context, off int64, dst []byte) error {
	if len(dst) == 0 {
		return nil
	}
	body, err := r.openRange(ctx, off, int64(len(dst)))
	if err != nil {
		return err
	}
	defer body.Close()
	_, err = io.ReadFull(body, dst)
	return err
}

func (r *Source) FetchToWriter(ctx context.Context, srcOff, length int64, dst io.Writer, onChunk func(int64)) error {
	body, err := r.openRange(ctx, srcOff, length)
	if err != nil {
		return err
	}
	defer body.Close()
	buf := make([]byte, 128<<10)
	var written int64
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			count, werr := dst.Write(buf[:n])
			written += int64(count)
			if werr != nil {
				return body.failure(written, werr)
			}
			if count != n {
				return body.failure(written, io.ErrShortWrite)
			}
			if onChunk != nil {
				onChunk(int64(n))
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}
