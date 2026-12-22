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
)

func TestBaseImport(t *testing.T) {
	data := make([]byte, 4<<20)
	data[0], data[4095], data[131072], data[len(data)-1] = 1, 2, 3, 4
	b := BaseImport{int64(len(data)), 64 << 30, fmt.Sprintf("%x", sha256.Sum256(data))}
	dir := t.TempDir()
	write := func(w io.Writer) error {
		for i := 0; i < len(data); i += 1013 {
			if _, err := w.Write(data[i:min(i+1013, len(data))]); err != nil {
				return err
			}
		}
		return nil
	}
	if err := b.WriteBase(t.Context(), dir, write); err != nil {
		t.Fatal(err)
	}
	if err := b.WriteBase(t.Context(), dir, write); !errors.Is(err, os.ErrExist) {
		t.Fatal("overwrote base", err)
	}
	p := filepath.Join(dir, "Disk.img")
	st, err := os.Stat(p)
	if err != nil || st.Size() != 64<<30 || st.Mode().Perm()&0222 != 0 {
		t.Fatal(st, err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := make([]byte, len(data))
	if _, err = f.ReadAt(out, 0); err != nil || !bytes.Equal(data, out) {
		t.Fatal("changed sector stream", err)
	}
	if _, err = f.ReadAt(out[:512], (64<<30)-512); err != nil || !bytes.Equal(out[:512], make([]byte, 512)) {
		t.Fatal("tail", err)
	}
	if n := diskFileUsage(p).bytes; n != nil {
		if *n >= int64(len(data)) {
			t.Fatal("zero ranges allocated", *n)
		}
		t.Logf("virtual 64 GiB, allocated %d B", *n)
	}
}

func TestBaseImportUnalignedGap(t *testing.T) {
	// Force a direct bufio write ending mid-page, then a zero-only buffer.
	// Both data bytes bordering the gap must survive reclamation.
	const split = (128 << 10) + 513
	const next = split + (1 << 20)
	data := make([]byte, 2<<20)
	data[split-1], data[next] = 1, 2
	b := BaseImport{int64(len(data)), int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data))}
	dir := t.TempDir()
	err := b.WriteBase(t.Context(), dir, func(w io.Writer) error {
		for _, part := range [][]byte{data[:split], data[split:next], data[next:]} {
			if _, err := w.Write(part); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Disk.img")
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("changed unaligned sector stream", err)
	}
	if n := diskFileUsage(path).bytes; n == nil || *n >= next-split {
		t.Fatal("expected a sparse gap between data writes")
	}
}

func TestBaseImportAbort(t *testing.T) {
	for _, reason := range []string{"short", "overrun", "digest", "upstream", "cancel", "AEA1", "koly", "QFI\xfb"} {
		t.Run(reason, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			data := make([]byte, 1024)
			if reason == "koly" {
				copy(data[512:], reason)
			} else {
				copy(data, reason)
			}
			b := BaseImport{1024, 1 << 30, fmt.Sprintf("%x", sha256.Sum256(data))}
			err := b.WriteBase(ctx, dir, func(w io.Writer) error {
				switch reason {
				case "short":
					data = data[:511]
				case "overrun":
					data = append(data, 0)
				case "digest":
					data[16]++
				case "cancel":
					cancel()
				}
				_, _ = w.Write(data)
				if reason == "upstream" {
					return errors.New("invalid upstream trailer")
				}
				return nil
			})
			if err == nil {
				t.Fatal("accepted bad import")
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("leaked raw stage", files, err)
			}
		})
	}
}
