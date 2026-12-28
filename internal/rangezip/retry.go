package rangezip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"syscall"
	"time"
)

const maxAttempts = 3

func safeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "<invalid URL>"
	}
	return u.Scheme + "://" + u.Host + u.EscapedPath()
}

// Even the cause of a url.Error can contain a signed redirect URL. Keep it
// available to errors.Is/As, but don't interpolate it into diagnostics.
type transportError struct {
	cause   error
	message string
	retry   bool
}

func (e *transportError) Error() string { return e.message }
func (e *transportError) Unwrap() error { return e.cause }

func transportFailure(err error) error {
	var network net.Error
	var op *net.OpError
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		// Never expose a truncated stream as a successful EOF to archive/zip.
		return &transportError{io.ErrUnexpectedEOF, "远端分片读取截断 (unexpected EOF)", true}
	case errors.As(err, &network) && network.Timeout():
		return &transportError{err, "网络超时 (i/o timeout)", true}
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.ECONNABORTED), errors.Is(err, syscall.EPIPE),
		errors.Is(err, net.ErrClosed), errors.Is(err, io.ErrClosedPipe), errors.As(err, &op) && (op.Op == "read" || op.Op == "write"):
		return &transportError{err, "网络连接中断", true}
	default:
		return &transportError{err, "HTTP 传输失败", false}
	}
}

// Wait only for transient transport faults. Response validation, disk writes
// and ZIP checksums are deliberately outside the retry policy.
func waitRetry(ctx context.Context, attempt int, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	fault, ok := err.(*transportError)
	if !ok || !fault.retry || attempt >= maxAttempts {
		return err
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
	}
	return ctx.Err()
}

// One budget covers both opening and consuming a logical range. Retrying
// below the inflater keeps its state and the writer's hashes/progress intact.
type rangeStream struct {
	source              *Source
	ctx                 context.Context
	start, length, read int64
	attempts            int
	body                io.ReadCloser
	pending             error
}

func (s *rangeStream) Close() error { return s.release(io.ErrClosedPipe) }

func (s *rangeStream) release(pending error) error {
	s.pending = pending
	if s.body == nil {
		return nil
	}
	err := s.body.Close()
	s.body = nil
	return err
}

func (s *rangeStream) failure(done int64, err error) error {
	return fmt.Errorf("GET %s Range bytes=%d-%d，偏移 %d，进度 %d/%d 字节，尝试 %d/%d：%w",
		safeURL(s.source.url), s.start, s.start+s.length-1, s.start+done, done, s.length, s.attempts, maxAttempts, err)
}

func (s *rangeStream) Read(p []byte) (int, error) {
	for s.read < s.length {
		if err := s.ctx.Err(); err != nil {
			return 0, s.failure(s.read, err)
		}
		if s.pending != nil {
			// Don't let an ignored retry trigger a second, full-archive download.
			if s.read != 0 && errors.Is(s.pending, ErrRangeUnsupported) {
				return 0, s.failure(s.read, errors.New("服务器忽略续传分片 (HTTP 200)"))
			}
			// Never join bytes from separate responses without a strong pin.
			if s.read != 0 && !s.source.CanResume() {
				return 0, s.failure(s.read, s.pending)
			}
			if err := waitRetry(s.ctx, s.attempts, s.pending); err != nil {
				return 0, s.failure(s.read, err)
			}
			s.pending = nil
		}
		if s.body == nil {
			s.attempts++
			s.body, s.pending = s.source.requestRange(s.ctx, s.start+s.read, s.length-s.read)
			if s.pending != nil {
				continue
			}
		}
		n, err := s.body.Read(p[:min(int64(len(p)), s.length-s.read)])
		s.read += int64(n)
		if s.read == s.length {
			_ = s.Close()
			return n, io.EOF
		}
		if err != nil {
			_ = s.release(transportFailure(err))
			if n == 0 {
				continue
			}
			// Deliver bytes first. If the writer fails, there is no next Read.
		}
		return n, nil
	}
	return 0, io.EOF
}
