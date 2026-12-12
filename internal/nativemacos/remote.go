package nativemacos

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Kuddev/sinapis/internal/rangezip"
)

type Component string

const (
	SystemImage    Component = "OS"
	RestoreRamDisk Component = "RestoreRamDisk"
)

type Image struct {
	Name  string
	Bytes int64
	CRC32 uint32
}

type RemoteIPSW struct {
	Info   FirmwareInfo
	source *rangezip.Source
	images map[Component]Image
}

// OpenRemoteIPSW resolves both images from a single Erase or Update identity.
// AEA-wrapped images are returned as stored, without decryption.
func OpenRemoteIPSW(ctx context.Context, client *http.Client, url, product, behavior string) (*RemoteIPSW, error) {
	board := macBoards[product]
	if board == "" || (behavior != "Erase" && behavior != "Update") {
		return nil, errors.New("必须指定 Apple Silicon Mac 机型及 Erase 或 Update 恢复方式")
	}
	source, err := rangezip.Open(ctx, client, url, true)
	if err != nil {
		return nil, err
	}
	z, err := readDirectory(ctx, source, source.Size())
	if err != nil {
		return nil, err
	}
	source.StreamEntries(z)
	info, ids, err := inspectDirectory(ctx, z, source.Size(), product, board)
	if err != nil {
		return nil, err
	}
	images, err := selectImages(z, ids, board, behavior, source.Size())
	if err != nil {
		return nil, err
	}
	return &RemoteIPSW{Info: info, source: source, images: images}, nil
}

func selectImages(z *zip.Reader, ids []identity, board, behavior string, size int64) (map[Component]Image, error) {
	var system, ram string
	for _, id := range ids {
		// Some customer identities carry OS metadata but no restore ramdisk.
		if id.board != board || id.behavior != behavior || id.systemImage == "" || id.ramDisk == "" {
			continue
		}
		if system != "" && (system != id.systemImage || ram != id.ramDisk) {
			return nil, errors.New("恢复身份对应多组镜像")
		}
		system, ram = id.systemImage, id.ramDisk
	}
	if system == "" || system == ram {
		return nil, fmt.Errorf("没有 %s %s 对应的完整恢复镜像", board, behavior)
	}
	images := make(map[Component]Image, 2)
	for kind, name := range map[Component]string{SystemImage: system, RestoreRamDisk: ram} {
		f, err := imageFile(z, name, size)
		if err != nil {
			return nil, err
		}
		images[kind] = Image{Name: name, Bytes: int64(f.UncompressedSize64), CRC32: f.CRC32}
	}
	return images, nil
}

func imageFile(z *zip.Reader, name string, size int64) (*zip.File, error) {
	if !strings.HasSuffix(name, ".dmg") && !strings.HasSuffix(name, ".dmg.aea") {
		return nil, fmt.Errorf("恢复镜像路径无效 %q", name)
	}
	for _, f := range z.File {
		if f.Name != name {
			continue
		}
		if !f.Mode().IsRegular() || f.Flags&1 != 0 || f.UncompressedSize64 == 0 || f.CompressedSize64 == 0 || f.CompressedSize64 > uint64(size) ||
			(f.Method != zip.Store && f.Method != zip.Deflate) || f.Method == zip.Store && f.CompressedSize64 != f.UncompressedSize64 {
			return nil, fmt.Errorf("恢复镜像条目无效 %q", name)
		}
		return f, nil
	}
	return nil, fmt.Errorf("IPSW 缺少恢复镜像 %q", name)
}

func (r *RemoteIPSW) Image(kind Component) (Image, bool) {
	image, ok := r.images[kind]
	return image, ok
}

// Stream verifies the expanded length, ZIP CRC and optional trusted SHA-256.
// The caller must discard any output on failure.
func (r *RemoteIPSW) Stream(ctx context.Context, kind Component, dst io.Writer, expectedSHA256 string) (string, error) {
	image, ok := r.Image(kind)
	if !ok || dst == nil {
		return "", errors.New("恢复镜像类型或输出无效")
	}
	if expectedSHA256 != "" {
		if len(expectedSHA256) != sha256.Size*2 {
			return "", errors.New("恢复镜像 SHA-256 长度无效")
		}
		if _, err := hex.DecodeString(expectedSHA256); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Bind header, body and data descriptor reads to this transfer's context.
	source := r.source.WithContext(ctx)
	z, err := readDirectory(ctx, source, source.Size())
	if err != nil {
		return "", err
	}
	source.StreamEntries(z)
	f, err := imageFile(z, image.Name, source.Size())
	if err != nil {
		return "", err
	}
	if f.UncompressedSize64 != uint64(image.Bytes) || f.CRC32 != image.CRC32 {
		return "", zip.ErrFormat
	}
	offset, err := f.DataOffset()
	if err != nil {
		return "", err
	}
	if offset < 0 || offset > source.Size()-int64(f.CompressedSize64) {
		return "", zip.ErrFormat
	}
	stream, err := f.Open()
	if err != nil {
		return "", err
	}
	defer stream.Close()
	sum, crc := sha256.New(), crc32.NewIEEE()
	writer := io.MultiWriter(dst, sum, crc)
	var written int64
	buf := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := stream.Read(buf)
		if n > 0 {
			if int64(n) > image.Bytes-written {
				return "", zip.ErrFormat
			}
			if _, werr := writer.Write(buf[:n]); werr != nil {
				return "", werr
			}
			written += int64(n)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if written != image.Bytes || crc.Sum32() != image.CRC32 {
		return "", zip.ErrChecksum
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	if expectedSHA256 != "" && !strings.EqualFold(digest, expectedSHA256) {
		return "", errors.New("恢复镜像 SHA-256 不符")
	}
	return digest, nil
}

// Extract publishes only verified images, without replacing an existing path.
func (r *RemoteIPSW) Extract(ctx context.Context, kind Component, target, expectedSHA256 string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			err = os.ErrExist
		}
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(target), ".restore-*.part")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	digest, err := r.Stream(ctx, kind, file, expectedSHA256)
	if err != nil {
		return "", err
	}
	if err := errors.Join(file.Sync(), file.Close(), ctx.Err()); err != nil {
		return "", err
	}
	if err := os.Link(file.Name(), target); err != nil {
		return "", err
	}
	return digest, nil
}
