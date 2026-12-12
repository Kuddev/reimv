package iosbuild

import (
	"archive/zip"
	"bufio"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// ErrRangeUnsupported indicates the remote HTTP endpoint does not advertise
// byte-range downloads; callers should fall back to full archive fetch.
var ErrRangeUnsupported = errors.New("远端服务器不支持 HTTP Range 断点分片读取")

const (
	remoteZIPTailPrefetch = 256 << 10 // covers typical ZIP/ZIP64 EOCD + Central Directory
	remoteZIPChunkBytes   = 4 << 20   // 4 MiB parallel range chunk for Store entries
	remoteZIPMaxWorkers   = 8
	remoteZIPWindowBytes  = 2 << 20
)

// RemoteZIP reads a remote IPSW / CloudOS ZIP64 archive over HTTP Range without
// downloading the entire 10+ GiB archive to disk. Works identically on Windows and Linux.
type RemoteZIP struct {
	URL    string
	Size   int64
	ETag   string
	Reader *zip.Reader
	source *remoteRangeReaderAt
}

// CloudOSMergeMatcher selects only the CloudOS IPSW entries actually consumed
// by MergeRestoreTree and inspectTree, skipping multi-gigabyte unused rootfs
// payloads (*.dmg.aea) for both local archives and HTTP Range extraction.
func CloudOSMergeMatcher(name string) bool {
	cleaned := strings.TrimSuffix(name, "/")
	if cleaned == "BuildManifest.plist" || cleaned == "Restore.plist" {
		return true
	}
	for _, prefix := range []string{
		"Firmware/agx/",
		"Firmware/all_flash/",
		"Firmware/ane/",
		"Firmware/dfu/",
		"Firmware/pmp/",
	} {
		if cleaned == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(name, prefix) {
			return true
		}
	}
	if !strings.Contains(cleaned, "/") {
		return strings.HasPrefix(cleaned, "kernelcache.") || strings.HasSuffix(cleaned, ".dmg")
	}
	if path.Dir(cleaned) == "Firmware" {
		base := path.Base(cleaned)
		return strings.HasSuffix(base, ".im4p") || strings.HasSuffix(base, ".dmg.trustcache")
	}
	return false
}

type RemoteExtractOptions struct {
	Concurrency int
	ChunkBytes  int64
	// ResumeDir is a private, caller-locked sibling of the output tree.
	// With a strong ETag, retain contiguous Store prefixes across retries.
	ResumeDir string
	// CheckSpace receives the additional bytes needed before starting workers.
	// Only existing prefixes bound to this archive and strong ETag count.
	CheckSpace func(uint64) error
	// Progress is serialized. Counts are cumulative uncompressed bytes
	// across the selection, including concurrently written entries.
	Progress func(entry string, done, total int64)
}

type RemoteExtractedFile struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// OpenRemoteZIP probes the remote archive via HTTP HEAD and opens its ZIP64
// Central Directory using tail-cached HTTP Range reads.
func OpenRemoteZIP(ctx context.Context, client *http.Client, rawURL string) (*RemoteZIP, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HEAD %s 返回 HTTP %d", rawURL, resp.StatusCode)
	}
	if resp.ContentLength <= 0 {
		return nil, ErrRangeUnsupported
	}
	if !strings.Contains(strings.ToLower(resp.Header.Get("Accept-Ranges")), "bytes") {
		return nil, ErrRangeUnsupported
	}
	src := &remoteRangeReaderAt{
		ctx:      ctx,
		client:   client,
		url:      rawURL,
		size:     resp.ContentLength,
		etag:     resp.Header.Get("ETag"),
		requests: new(atomic.Int64),
	}
	if err := src.prefetchTail(ctx); err != nil {
		return nil, err
	}
	zr, err := src.archive()
	if err != nil {
		return nil, fmt.Errorf("解析远端 ZIP 目录失败：%w", err)
	}
	return &RemoteZIP{
		URL:    rawURL,
		Size:   src.size,
		ETag:   src.etag,
		Reader: zr,
		source: src,
	}, nil
}

// RangeRequests returns the number of HTTP Range GET calls performed so far.
func (rz *RemoteZIP) RangeRequests() int64 { return rz.source.requests.Load() }

// CanResume reports whether If-Match can pin subsequent requests to this ZIP.
func (rz *RemoteZIP) CanResume() bool {
	return strongETag(rz.source.etag)
}

func strongETag(tag string) bool {
	return len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' && !strings.ContainsAny(tag[1:len(tag)-1], "\" \t\r\n")
}

// Inspect validates product/board metadata directly against the remote ZIP
// without downloading the full IPSW.
func (rz *RemoteZIP) Inspect(expectedProduct, expectedBoard string) (FirmwareInfo, error) {
	return inspectArchive(rz.Reader, rz.Size, expectedProduct, expectedBoard, nil)
}

// ExtractSelected downloads only matching entries directly into destDir,
// eliminating the need to store a duplicate 10+ GiB .ipsw file on disk.
// Large uncompressed (Store) entries are fetched with parallel HTTP Range
// chunks directly via WriteAt and verified with SHA-256.
func (rz *RemoteZIP) ExtractSelected(ctx context.Context, destDir string, match func(name string) bool, opts RemoteExtractOptions) ([]RemoteExtractedFile, error) {
	if match == nil {
		return nil, errors.New("必须提供条目过滤函数")
	}
	workers := opts.Concurrency
	if workers <= 0 {
		workers = 4
	}
	if workers > remoteZIPMaxWorkers {
		workers = remoteZIPMaxWorkers
	}
	chunkBytes := opts.ChunkBytes
	if chunkBytes <= 0 {
		chunkBytes = remoteZIPChunkBytes
	}
	if err := os.MkdirAll(destDir, 0700); err != nil {
		return nil, err
	}

	// Bind header, entry and descriptor reads to this extraction. The
	// central directory normally fits in the already cached archive tail.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	src := *rz.source
	src.ctx = ctx
	archive, err := src.archive()
	if err != nil {
		return nil, err
	}
	var selected []*zip.File
	var expanded uint64
	seen := make(map[string]struct{})
	for _, entry := range archive.File {
		if err := safeArchiveName(entry.Name); err != nil {
			return nil, err
		}
		if entry.FileInfo().IsDir() || !match(entry.Name) {
			continue
		}
		if entry.Mode()&os.ModeSymlink != 0 || !entry.Mode().IsRegular() {
			return nil, fmt.Errorf("远端归档包含非普通文件：%s", entry.Name)
		}
		if entry.Flags&1 != 0 || entry.CompressedSize64 > uint64(src.size) ||
			entry.Method == zip.Store && entry.CompressedSize64 != entry.UncompressedSize64 {
			return nil, zip.ErrFormat
		}
		if entry.UncompressedSize64 > 128<<30-expanded || len(selected) >= 65536 {
			return nil, errors.New("远端固件解包大小或条目数超限")
		}
		expanded += entry.UncompressedSize64
		key := strings.ToLower(entry.Name)
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("远端归档存在大小写冲突条目：%s", entry.Name)
		}
		seen[key] = struct{}{}
		selected = append(selected, entry)
	}
	if len(selected) == 0 {
		return nil, errors.New("远端归档中没有匹配目标的条目")
	}
	var resume *os.Root
	if opts.ResumeDir != "" && rz.CanResume() {
		resume, err = openResumeDir(opts.ResumeDir)
		if err != nil {
			return nil, err
		}
		defer resume.Close()
		// Start the large system images first. Small adjacent components
		// retain archive order so they still share the range windows.
		sort.SliceStable(selected, func(i, j int) bool {
			a, b := selected[i].CompressedSize64, selected[j].CompressedSize64
			return a > uint64(chunkBytes) && a > b
		})
	}

	var prefixes map[*zip.File]*storedPrefix
	if opts.CheckSpace != nil {
		remaining := expanded
		if resume != nil {
			prefixes = make(map[*zip.File]*storedPrefix)
			for _, entry := range selected {
				if entry.Method != zip.Store || entry.UncompressedSize64 <= uint64(chunkBytes) {
					continue
				}
				prefix, err := rz.storedPrefix(resume, entry)
				if err != nil {
					return nil, err
				}
				prefixes[entry] = prefix
				if prefix.info != nil {
					remaining -= uint64(prefix.info.Size())
				}
			}
		}
		if err := opts.CheckSpace(remaining); err != nil {
			return nil, err
		}
	}
	results := make([]RemoteExtractedFile, len(selected))
	var progress func(string, int64)
	if opts.Progress != nil {
		var progressMu sync.Mutex
		var done int64
		progress = func(name string, delta int64) {
			progressMu.Lock()
			defer progressMu.Unlock()
			done += delta
			opts.Progress(name, done, int64(expanded))
		}
	}

	// Process large Store entries with parallel range chunks; smaller / Deflate
	// entries run concurrently across the entry worker pool.
	type job struct {
		index int
		entry *zip.File
	}
	jobs := make(chan job)
	var wg sync.WaitGroup
	var firstErr error
	var errMu sync.Mutex
	setErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
		errMu.Unlock()
	}

	workerCount := min(workers, len(selected))
	// Firmware bundles put dozens of tiny headers and components next to
	// each other. Only bulk extraction benefits from speculative reads.
	if len(selected) >= 16 && src.size >= 64<<20 {
		src.windows = make([]rangeWindow, workerCount)
	}
	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if ctx.Err() != nil {
					return
				}
				var rec RemoteExtractedFile
				var err error
				if resume != nil && j.entry.Method == zip.Store && j.entry.UncompressedSize64 > uint64(chunkBytes) {
					rec, err = rz.resumeStored(ctx, resume, j.entry, prefixes[j.entry], progress)
				} else {
					rec, err = rz.extractOne(ctx, destDir, j.entry, workers/workerCount, chunkBytes, progress)
				}
				if err != nil {
					setErr(err)
					return
				}
				results[j.index] = rec
			}
		}()
	}
dispatch:
	for i, entry := range selected {
		select {
		case jobs <- job{index: i, entry: entry}:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Keep completed images beside their partial siblings until every
	// entry succeeds. A failed request must not cost another system image.
	if resume != nil {
		for i, rec := range results {
			target := filepath.Join(destDir, filepath.FromSlash(rec.Name))
			if rec.Path == target {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return nil, err
			}
			if err := os.Rename(rec.Path, target); err != nil {
				return nil, err
			}
			results[i].Path = target
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Name < results[j].Name })
	return results, nil
}

func (rz *RemoteZIP) extractOne(ctx context.Context, destDir string, entry *zip.File, workers int, chunkBytes int64, progress func(string, int64)) (RemoteExtractedFile, error) {
	target := filepath.Join(destDir, filepath.FromSlash(entry.Name))
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return RemoteExtractedFile{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".sinapis-*.part")
	if err != nil {
		return RemoteExtractedFile{}, err
	}
	part := tmp.Name()
	defer os.Remove(part)
	defer tmp.Close()

	size := int64(entry.UncompressedSize64)
	var digest string
	// With a single worker, stream and hash once instead of fragmenting
	// the request and reading the whole file back for verification.
	if entry.Method == zip.Store && size > chunkBytes && workers > 1 {
		dataOffset, err := entry.DataOffset()
		if err != nil {
			return RemoteExtractedFile{}, err
		}
		if err := rz.downloadStoreParallel(ctx, entry.Name, dataOffset, size, tmp, workers, chunkBytes, progress); err != nil {
			return RemoteExtractedFile{}, err
		}
		digest, err = hashStoredEntry(ctx, tmp, entry)
		if err != nil {
			return RemoteExtractedFile{}, err
		}
	} else {
		digest, err = extractStream(ctx, entry, tmp, progress)
		if err != nil {
			return RemoteExtractedFile{}, err
		}
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return RemoteExtractedFile{}, err
	}
	if err := ctx.Err(); err != nil {
		return RemoteExtractedFile{}, err
	}
	if err := os.Rename(part, target); err != nil {
		return RemoteExtractedFile{}, err
	}
	return RemoteExtractedFile{Name: entry.Name, Path: target, Bytes: size, SHA256: digest}, nil
}

func extractStream(ctx context.Context, entry *zip.File, f *os.File, progress func(string, int64)) (string, error) {
	rc, err := entry.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	size := int64(entry.UncompressedSize64)
	h := sha256.New()
	var written int64
	buf := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, rerr := rc.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return "", werr
			}
			_, _ = h.Write(buf[:n])
			written += int64(n)
			if progress != nil {
				progress(entry.Name, int64(n))
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	if written != size {
		return "", fmt.Errorf("远端条目 %s 大小不符：得到 %d，期望 %d", entry.Name, written, size)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (rz *RemoteZIP) downloadStoreParallel(ctx context.Context, name string, dataOffset, size int64, f *os.File, workers int, chunkBytes int64, progress func(string, int64)) error {
	if dataOffset < 0 || dataOffset > rz.Size-size {
		return zip.ErrFormat
	}
	if err := f.Truncate(size); err != nil {
		return err
	}

	type span struct{ relStart, length int64 }
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan span)
	var wg sync.WaitGroup
	var firstErr error
	var errMu sync.Mutex
	setErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
		errMu.Unlock()
	}

	nWorkers := min(int64(workers), (size-1)/chunkBytes+1)
	for range nWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sp := range ch {
				if ctx.Err() != nil {
					return
				}
				if err := rz.source.fetchToWriter(ctx, dataOffset+sp.relStart, sp.length, io.NewOffsetWriter(f, sp.relStart), func(delta int64) {
					if progress != nil {
						progress(name, delta)
					}
				}); err != nil {
					setErr(err)
					return
				}
			}
		}()
	}
dispatch:
	for off := int64(0); off < size; off += chunkBytes {
		select {
		case ch <- span{relStart: off, length: min(chunkBytes, size-off)}:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(ch)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func hashStoredEntry(ctx context.Context, f *os.File, entry *zip.File) (string, error) {
	// WriteAt leaves the sequential file offset at zero. Reuse this pass
	// to validate the CRC bypassed by direct parallel range downloads.
	h := sha256.New()
	crc := crc32.NewIEEE()
	n, err := io.Copy(io.MultiWriter(h, crc), &contextReader{ctx: ctx, r: f})
	if err != nil {
		return "", err
	}
	if uint64(n) != entry.UncompressedSize64 || crc.Sum32() != entry.CRC32 {
		return "", zip.ErrChecksum
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type remoteRangeReaderAt struct {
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
func (r *remoteRangeReaderAt) readWindows(dst []byte, off int64) error {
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

func (r *remoteRangeReaderAt) prefetchTail(ctx context.Context) error {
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

func (r *remoteRangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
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
func (r *remoteRangeReaderAt) archive() (*zip.Reader, error) {
	zr, err := zip.NewReader(r, r.size)
	if err != nil {
		return nil, err
	}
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
	return zr, nil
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

func (r *remoteRangeReaderAt) openRange(ctx context.Context, off, length int64) (io.ReadCloser, error) {
	if off < 0 || length <= 0 || length > r.size-off {
		return nil, zip.ErrFormat
	}
	end := off + length - 1
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, end))
	if strongETag(r.etag) {
		req.Header.Set("If-Match", r.etag)
	}
	r.requests.Add(1)
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusPreconditionFailed || r.etag != "" && resp.Header.Get("ETag") != "" && resp.Header.Get("ETag") != r.etag:
		err = errors.New("远端归档 ETag 已变化，中止分片读取")
	case resp.StatusCode != http.StatusPartialContent:
		err = ErrRangeUnsupported
	case resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", off, end, r.size) ||
		resp.ContentLength >= 0 && resp.ContentLength != length ||
		resp.Header.Get("Content-Encoding") != "" && resp.Header.Get("Content-Encoding") != "identity":
		err = errors.New("远端归档返回的字节范围与请求不符")
	default:
		return resp.Body, nil
	}
	resp.Body.Close()
	return nil, err
}

func (r *remoteRangeReaderAt) fetchRange(ctx context.Context, off int64, dst []byte) error {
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

func (r *remoteRangeReaderAt) fetchToWriter(ctx context.Context, srcOff, length int64, dst io.Writer, onChunk func(int64)) error {
	body, err := r.openRange(ctx, srcOff, length)
	if err != nil {
		return err
	}
	defer body.Close()
	buf := make([]byte, 128<<10)
	var written int64
	for written < length {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := body.Read(buf[:min(int64(len(buf)), length-written)])
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}
			written += int64(n)
			if onChunk != nil {
				onChunk(int64(n))
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if written != length {
		return fmt.Errorf("远端分片读取截断：%d != %d", written, length)
	}
	return nil
}
