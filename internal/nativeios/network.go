package nativeios

import "github.com/Kuddev/reimv/internal/store"

func (d Driver) downloadCache() (*store.Cache, error) {
	if d.DownloadOptions == nil {
		return store.New(d.CacheDir, d.Proxy)
	}
	return store.NewWithOptions(d.CacheDir, *d.DownloadOptions)
}
