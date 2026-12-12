package ipa

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Options struct {
	Device            Device
	StripIncompatible bool
	StripWatch        bool
}

type Prepared struct {
	Output            string            `json:"output"`
	Removed           map[string]string `json:"removed"`
	RequiresResigning bool              `json:"requires_resigning"`
}

func removableIssue(issue error) bool {
	return errors.Is(issue, ErrPlatform) || errors.Is(issue, ErrUnsupportedArch) ||
		errors.Is(issue, ErrSimulatorBinary) || errors.Is(issue, ErrMinimumOS) ||
		errors.Is(issue, ErrCapability) || errors.Is(issue, ErrUnsigned)
}

func (a *archive) omit(target string, opts Options, issue error) bool {
	// Malformed or encrypted code always fails preflight, even inside an
	// optional subtree. Only remove a complete top-level companion bundle.
	if issue != nil && !removableIssue(issue) {
		return false
	}
	parts := strings.SplitN(strings.TrimPrefix(target, a.root), "/", 3)
	if len(parts) != 3 {
		return false
	}
	root := a.root + parts[0] + "/" + parts[1] + "/"
	if parts[0] == "Watch" && strings.HasSuffix(parts[1], ".app") && opts.StripWatch {
		a.remove[root] = "WatchKit"
		return true
	}
	if opts.StripIncompatible && issue != nil && (parts[0] == "PlugIns" || parts[0] == "Extensions") && strings.HasSuffix(parts[1], ".appex") {
		a.remove[root] = target + ": " + issue.Error()
		return true
	}
	return false
}

// Prepare publishes a new archive for re-signing. The source and surviving
// executables remain untouched. Never carry the stale outer resource seal.
func Prepare(ctx context.Context, input, output string, opts Options) (Prepared, error) {
	var result Prepared
	if !opts.StripWatch && !opts.StripIncompatible {
		return result, errors.New("需要显式选择要移除的扩展类型")
	}
	if output == "" {
		return result, errors.New("需要新的 IPA 输出路径")
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		return result, errors.New("IPA 输出路径必须为新文件")
	}
	src, err := os.Open(input)
	if err != nil {
		return result, err
	}
	defer src.Close()
	stat, err := src.Stat()
	if err != nil {
		return result, err
	}
	if !stat.Mode().IsRegular() {
		return result, errors.New("IPA 必须是普通文件")
	}
	a, err := openArchive(ctx, src, stat.Size())
	if err != nil {
		return result, err
	}
	if _, err := a.scan(ctx, opts); err != nil {
		return result, err
	}
	if len(a.remove) == 0 {
		return result, errors.New("没有符合条件的可移除扩展，源文件未改变")
	}
	tmp, err := os.CreateTemp(filepath.Dir(output), ".ipa-*.partial")
	if err != nil {
		return result, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	zw := zip.NewWriter(tmp)
	for _, f := range a.zip.File {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if a.removed(f.Name) || strings.HasPrefix(f.Name, a.root+"_CodeSignature/") {
			continue
		}
		if err := copyMember(ctx, zw, f); err != nil {
			return result, fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	if err := errors.Join(zw.Close(), tmp.Sync()); err != nil {
		return result, err
	}
	size, err := tmp.Seek(0, io.SeekEnd)
	if err != nil {
		return result, err
	}
	info, err := ReadContext(ctx, tmp, size)
	if err != nil {
		return result, err
	}
	if _, err := info.CheckDevice(opts.Device); err != nil {
		return result, err
	}
	if err := tmp.Close(); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := os.Link(tmp.Name(), output); err != nil {
		return result, err
	}
	return Prepared{Output: output, Removed: a.remove, RequiresResigning: true}, nil
}

func (a *archive) removed(name string) bool {
	parts := strings.SplitN(strings.TrimPrefix(name, a.root), "/", 3)
	if len(parts) != 3 || !strings.HasPrefix(name, a.root) {
		return false
	}
	_, ok := a.remove[a.root+parts[0]+"/"+parts[1]+"/"]
	return ok
}

func copyMember(ctx context.Context, zw *zip.Writer, f *zip.File) error {
	h := &zip.FileHeader{Name: f.Name, Method: f.Method, Modified: f.Modified}
	h.SetMode(f.Mode())
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	if f.FileInfo().IsDir() {
		return nil
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(w, contextReader{ctx, r})
	return errors.Join(copyErr, r.Close())
}
