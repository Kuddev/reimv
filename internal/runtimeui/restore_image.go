package runtimeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Kuddev/reimv/internal/catalog"
	"github.com/Kuddev/reimv/internal/host"
	"github.com/Kuddev/reimv/internal/store"
	"github.com/Kuddev/reimv/internal/uiapi"
)

// A stock image is not a provision request. Resolve only identifiers on the
// daemon side; never use a caller-supplied URL, filename or mirror.
func (b *Backend) downloadRestore(ctx context.Context, r uiapi.Request, emit func(uiapi.Event)) (uiapi.Event, error) {
	images, err := catalog.RestoreImages()
	if err != nil {
		return uiapi.Event{}, err
	}
	for _, img := range images {
		if img.Version != r.Version || r.ID != "" && r.ID != img.Build || r.System != "ios" {
			continue
		}
		_, root, _, _ := b.config()
		dir := r.Directory
		if dir == "" {
			dir = filepath.Join(filepath.Dir(root), "IPSW")
		}
		if !filepath.IsAbs(dir) {
			return uiapi.Event{}, errors.New("请选择镜像保存目录的绝对路径")
		}
		cache, err := b.downloadCache(root, "")
		if err != nil {
			return uiapi.Event{}, err
		}
		defer cache.Close()
		return saveRestoreImage(ctx, cache, img, dir, emit)
	}
	return uiapi.Event{}, fmt.Errorf("Apple 镜像目录中没有匹配的版本：%s / %s", r.Version, r.ID)
}

func saveRestoreImage(ctx context.Context, cache *store.Cache, img catalog.RestoreImage, dir string, emit func(uiapi.Event)) (uiapi.Event, error) {
	if err := catalog.ValidateImageURL(img.URL); err != nil {
		return uiapi.Event{}, err
	}
	dst := filepath.Join(dir, filepath.Base(img.URL))
	cache.Client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("Apple 镜像重定向次数过多")
		}
		return catalog.ValidateImageURL(req.URL.String())
	}
	var size int64
	var hash string
	if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
		if emit != nil {
			emit(uiapi.Event{Stage: "正在获取下载大小…"})
		}
		meta := catalog.New(cache.Client).ImageMetadata(ctx, img.URL)
		if ctx.Err() != nil {
			return uiapi.Event{}, ctx.Err()
		}
		if meta.Bytes <= 0 || meta.MetadataError != "" {
			return uiapi.Event{}, fmt.Errorf("无法确认 Apple 镜像大小：%s", meta.MetadataError)
		}
		size, hash = meta.Bytes, meta.SHA256
		remaining := size
		if st, err := os.Lstat(dst + ".part"); err == nil && st.Mode().IsRegular() && st.Size() <= size {
			remaining -= st.Size()
		}
		if err := host.RequireDiskBytes(dir, uint64(remaining)+(128<<20)); err != nil {
			return uiapi.Event{}, err
		}
	}
	var last time.Time
	var stage string
	result, err := cache.DownloadSourceChecked(ctx, img.URL, dst, size, hash, func(p store.Progress) {
		if emit == nil || p.Stage == "complete" || (p.Stage == stage && time.Since(last) < 150*time.Millisecond && p.Bytes != p.Total) {
			return
		}
		last, stage = time.Now(), p.Stage
		label := "下载中"
		if stage == "verify" {
			label = "校验文件"
		}
		emit(uiapi.Event{Stage: label, Bytes: p.Bytes, Total: p.Total})
	})
	if err != nil {
		return uiapi.Event{}, err
	}
	data, err := json.Marshal(result)
	return uiapi.Event{Stage: "镜像已保存", Detail: result.Path, Bytes: result.Bytes, Total: result.Bytes, ResultJSON: data}, err
}
