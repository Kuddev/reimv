package vm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kuddev/reimv/internal/sparse"
)

type countedSnapshotSource struct {
	*bytes.Reader
	read int
}

func (r *countedSnapshotSource) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.read += n
	return n, err
}

func TestSnapshotReadsOnlyAllocatedExtents(t *testing.T) {
	const size = 3<<20 + 17
	data := make([]byte, size)
	copy(data[123:], "one")
	copy(data[2<<20:], "two")
	next := func(off int64) (int64, int64) {
		switch off {
		case 0:
			return 123, 126
		case 126:
			return 2 << 20, 2<<20 + 3
		case 2<<20 + 3:
			return size, size
		}
		t.Fatalf("unexpected extent cursor %d", off)
		return 0, 0
	}
	for _, mode := range []string{"sparse", "dense-fallback", "verify-only"} {
		t.Run(mode, func(t *testing.T) {
			var dst *sectorWriter
			if mode != "verify-only" {
				f, err := os.CreateTemp(t.TempDir(), "copy")
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				dst = &sectorWriter{ctx: t.Context(), file: f, dense: mode == "dense-fallback"}
			}
			src := &countedSnapshotSource{Reader: bytes.NewReader(data)}
			digest, err := new(snapshotBuffer).streamSnapshot(t.Context(), src, size, next, dst)
			if err != nil || digest != fmt.Sprintf("%x", sha256.Sum256(data)) || src.read != 6 {
				t.Fatalf("digest=%q read=%d err=%v", digest, src.read, err)
			}
			if dst != nil {
				got, err := os.ReadFile(dst.file.Name())
				if err != nil || !bytes.Equal(got, data) {
					t.Fatal("changed logical stream", err)
				}
			}
		})
	}
}

func TestSnapshotExtentFailure(t *testing.T) {
	buf := new(snapshotBuffer)
	src := bytes.NewReader([]byte{1})
	if _, err := buf.streamSnapshot(t.Context(), src, 2, func(int64) (int64, int64) { return 0, 2 }, nil); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated extent accepted: %v", err)
	}
	if _, err := buf.streamSnapshot(t.Context(), src, 2, func(int64) (int64, int64) { return 1, 1 }, nil); err == nil {
		t.Fatal("accepted a non-progressing extent")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := buf.streamSnapshot(ctx, src, 1<<30, func(int64) (int64, int64) {
		cancel()
		return 1 << 30, 1 << 30
	}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled hole accepted: %v", err)
	}
}

func TestSnapshotMixedPageAllocationAndRollback(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, overlayName)
	// Every copy buffer contains data, so skipping only entirely zero
	// buffers would allocate the whole destination.
	data := make([]byte, 16*len(zeroChunk))
	for i := 0; i < len(data); i += len(zeroChunk) {
		data[i+basePageSize-1] = 42
	}
	if err := os.WriteFile(filepath.Join(dir, "Disk.img"), make([]byte, 4096), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, data, 0600); err != nil {
		t.Fatal(err)
	}
	rec, err := CreateSnapshot(t.Context(), dir, "mixed", SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(rec.Directory, overlayName)
	want := fmt.Sprintf("%x", sha256.Sum256(data))
	if n, digest, err := hashFile(t.Context(), saved); err != nil || n != int64(len(data)) || digest != want || rec.OverlaySHA256 != want {
		t.Fatalf("size=%d digest=%s err=%v", n, digest, err)
	}
	probe := filepath.Join(dir, "probe")
	if err := sparse.Create(probe, int64(len(data))); err == nil {
		if empty := diskFileUsage(probe).bytes; empty != nil && *empty == 0 {
			if used := diskFileUsage(saved).bytes; used != nil && *used >= int64(len(data)) {
				t.Fatalf("mixed buffers stored densely: %d bytes", *used)
			}
		}
	}
	if _, err := RestoreSnapshot(t.Context(), dir, rec.Name); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(live); err != nil || !bytes.Equal(got, data) {
		t.Fatal("restored data differ", err)
	}
	// Alter a byte inside a former hole without changing snapshot length.
	f, err := os.OpenFile(saved, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte{9}, int64(len(data)-1))
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSnapshot(t.Context(), dir, rec.Name); err == nil {
		t.Fatal("restored a tampered sparse file")
	}
	if got, err := os.ReadFile(live); err != nil || !bytes.Equal(got, data) {
		t.Fatal("verification failure changed live data", err)
	}
	if err := checkPendingRestore(dir); err != nil {
		t.Fatal(err)
	}
}
