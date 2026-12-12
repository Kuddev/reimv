package iosbuild

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
)

func openResumeDir(dir string) (*os.Root, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(dir); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, errors.New("固件续传目录无效")
	}
	return os.OpenRoot(dir)
}

// A Store entry is byte-identical to its range. Keep a contiguous prefix
// even on cancellation; replay it into both digests before appending.
func (rz *RemoteZIP) resumeStored(ctx context.Context, root *os.Root, entry *zip.File, progress func(string, int64)) (RemoteExtractedFile, error) {
	var result RemoteExtractedFile
	offset, err := entry.DataOffset()
	if err != nil {
		return result, err
	}
	src := rz.source
	size := int64(entry.UncompressedSize64)
	if offset < 0 || offset > src.size-size {
		return result, zip.ErrFormat
	}
	key := fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%d\x00%08x\x00%s", src.url, src.etag, src.size, offset, size, entry.CRC32, entry.Name)
	name := fmt.Sprintf("%x.part", sha256.Sum256([]byte(key)))
	st, err := root.Lstat(name)
	flags := os.O_RDWR
	switch {
	case errors.Is(err, os.ErrNotExist):
		flags |= os.O_CREATE | os.O_EXCL
	case err != nil:
		return result, err
	case !st.Mode().IsRegular() || st.Size() > size:
		return result, errors.New("固件续传文件无效")
	}
	f, err := root.OpenFile(name, flags, 0600)
	if err != nil {
		return result, err
	}
	defer f.Close()
	h, crc := sha256.New(), crc32.NewIEEE()
	hash := io.MultiWriter(h, crc)
	var done int64
	if st != nil {
		current, err := f.Stat()
		if err != nil || !os.SameFile(st, current) || st.Size() != current.Size() {
			return result, errors.New("固件续传文件已变化")
		}
		done, err = io.CopyN(hash, &contextReader{ctx: ctx, r: f}, st.Size())
		if err != nil {
			return result, err
		}
		if progress != nil && done > 0 {
			progress(entry.Name, done)
		}
	}
	if done < size {
		err := src.fetchToWriter(ctx, offset+done, size-done, io.MultiWriter(f, hash), func(n int64) {
			if progress != nil {
				progress(entry.Name, n)
			}
		})
		if err != nil {
			return result, err
		}
	}
	if crc.Sum32() != entry.CRC32 {
		_ = f.Close()
		_ = root.Remove(name)
		return result, zip.ErrChecksum
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return result, err
	}
	return RemoteExtractedFile{Name: entry.Name, Path: filepath.Join(root.Name(), name), Bytes: size, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}
