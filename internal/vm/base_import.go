package vm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/Kuddev/reimv/internal/sparse"
)

// BaseImport describes an expanded sector stream. Extra virtual capacity
// is a sparse zero tail. SHA256 covers exactly the supplied sectors.
type BaseImport struct {
	Bytes, VirtualBytes int64
	SHA256              string
}

// WriteBase writes into a private, unpublished stage. It never opens an
// existing disk for writing. An upstream verification error also aborts
// the import when the provider has already delivered the expected bytes.
func (b BaseImport) WriteBase(ctx context.Context, stage string, produce func(io.Writer) error) (err error) {
	want, e := hex.DecodeString(b.SHA256)
	if e != nil || len(want) != sha256.Size || b.Bytes < 512 || b.Bytes%512 != 0 || b.VirtualBytes < b.Bytes || b.VirtualBytes > 2048<<30 || b.VirtualBytes%512 != 0 || produce == nil {
		return errors.New("invalid raw base size or SHA-256")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = plainDirectory(stage, false); err != nil {
		return err
	}
	if err = CheckRawLayout(stage); err != nil {
		return err
	}
	path := filepath.Join(stage, "Disk.img")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			err = errors.Join(err, removeBackingLink(path))
		}
	}()
	if err = sparse.Enable(f); err != nil {
		return err
	}
	disk := &sectorWriter{ctx: ctx, file: f, sparseEnabled: true}
	buf := bufio.NewWriterSize(disk, 128<<10)
	digest := sha256.New()
	sink := &baseSink{ctx: ctx, dst: io.MultiWriter(digest, buf), remaining: b.Bytes}
	if err = produce(sink); err != nil {
		return err
	}
	if sink.failed != nil {
		return sink.failed
	}
	if sink.remaining != 0 {
		return io.ErrUnexpectedEOF
	}
	if !bytes.Equal(digest.Sum(nil), want) {
		return errors.New("expanded disk SHA-256 mismatch")
	}
	if err = buf.Flush(); err != nil {
		return err
	}
	// A trailing zero run and any extra virtual capacity need no data write.
	if err = f.Truncate(b.VirtualBytes); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	var first, last [4]byte
	if _, err = f.ReadAt(first[:], 0); err != nil {
		return err
	}
	if _, err = f.ReadAt(last[:], b.Bytes-512); err != nil {
		return err
	}
	if string(first[:]) == "QFI\xfb" || string(first[:]) == "AEA1" || string(last[:]) == "koly" {
		return errors.New("expected unpacked raw sectors, found a container")
	}
	if err = f.Chmod(0400); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return ctx.Err()
}

type baseSink struct {
	ctx       context.Context
	dst       io.Writer
	remaining int64
	failed    error
}

func (s *baseSink) Write(p []byte) (int, error) {
	if s.failed != nil {
		return 0, s.failed
	}
	if err := s.ctx.Err(); err != nil {
		s.failed = err
		return 0, err
	}
	if int64(len(p)) > s.remaining {
		s.failed = errors.New("expanded disk exceeds declared bytes")
		return 0, s.failed
	}
	n, err := s.dst.Write(p)
	s.failed = err
	s.remaining -= int64(n)
	return n, err
}

const basePageSize = 4096

type sectorWriter struct {
	ctx                  context.Context
	file                 *os.File
	offset               int64
	lastEnd              int64 // End of the last data write, even across zero-only buffers.
	sparseEnabled, dense bool
}

// Imports require sparse support up front. Snapshot copies try it only on
// the first gap, and can still write a dense copy on unsupported volumes.
func (w *sectorWriter) canSkipZeros() bool {
	if !w.sparseEnabled && !w.dense {
		w.sparseEnabled = sparse.Enable(w.file) == nil
		w.dense = !w.sparseEnabled
	}
	return w.sparseEnabled
}

// Coalesce adjacent nonzero pages into one write, leaving zero runs
// unallocated even when a decompressor emits a single large buffer.
func (w *sectorWriter) Write(p []byte) (int, error) {
	var zero [basePageSize]byte
	done := 0
	for done < len(p) {
		if err := w.ctx.Err(); err != nil {
			return done, err
		}
		start := done
		if w.dense {
			done = len(p)
		}
		for done < len(p) {
			n := min(len(zero), len(p)-done)
			if bytes.Equal(p[done:done+n], zero[:n]) {
				if !w.canSkipZeros() {
					done = len(p)
				}
				break
			}
			done += n
		}
		if start < done {
			off := w.offset + int64(start)
			// This writer owns the newly created file. Seek only across gaps:
			// blocking Windows WriteAt saves and restores the file pointer.
			if off > w.lastEnd {
				if _, err := w.file.Seek(off, io.SeekStart); err != nil {
					return start, err
				}
			}
			n, err := w.file.Write(p[start:done])
			if err != nil {
				return start + n, err
			}
			// The gap is inside EOF only after the following data write.
			if off > w.lastEnd {
				if err := reclaimBaseGap(w.file, w.lastEnd, off); err != nil {
					return done, err
				}
			}
			w.lastEnd = off + int64(n)
		}
		done += min(len(zero), len(p)-done)
	}
	w.offset += int64(done)
	return done, nil
}
