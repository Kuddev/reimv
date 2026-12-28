package runtimeui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kuddev/reimv/internal/catalog"
	"github.com/Kuddev/reimv/internal/store"
	"github.com/Kuddev/reimv/internal/uiapi"
)

type imageTransport func(*http.Request) (*http.Response, error)

func (t imageTransport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func TestStockImageDownloadResume(t *testing.T) {
	images, err := catalog.RestoreImages()
	if err != nil {
		t.Fatal(err)
	}
	img := images[0]
	if img.Version != "27.2" {
		t.Fatal(img.Version)
	}
	dir := t.TempDir()
	dst := filepath.Join(dir, filepath.Base(img.URL))
	data := bytes.Repeat([]byte("synthetic-test-fixture"), 12000)
	cache, err := store.New(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	cache.Connections = 1
	failDigest := false
	gets := 0
	cache.Client.Transport = imageTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != img.URL {
			t.Fatalf("wrong origin: %s", r.URL)
		}
		h := http.Header{}
		h.Set("Content-Length", fmt.Sprint(len(data)))
		h.Set("ETag", `"firmware"`)
		resp := &http.Response{StatusCode: 200, Request: r, Header: h, ContentLength: int64(len(data)), Body: http.NoBody}
		if r.Method == "HEAD" {
			hash := sha256.Sum256(data)
			if failDigest {
				hash[0] ^= 1
			}
			h.Set("Digest", "sha-256="+base64.StdEncoding.EncodeToString(hash[:]))
			return resp, nil
		}
		gets++
		payload := data
		if gets == 1 {
			payload = data[:65000]
		}
		if gets == 2 {
			if r.Header.Get("Range") != "bytes=65000-" || r.Header.Get("If-Range") != `"firmware"` {
				t.Fatal(r.Header)
			}
			payload = data[65000:]
			resp.StatusCode = 206
			resp.ContentLength = int64(len(payload))
			h.Set("Content-Length", fmt.Sprint(len(payload)))
			h.Set("Content-Range", fmt.Sprintf("bytes 65000-%d/%d", len(data)-1, len(data)))
		}
		resp.Body = io.NopCloser(bytes.NewReader(payload))
		return resp, nil
	})
	ctx := context.Background()
	if _, err := saveRestoreImage(ctx, cache, img, dir, nil); err == nil {
		t.Fatal("short read published")
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var progress bool
	e, err := saveRestoreImage(ctx, cache, img, dir, func(e uiapi.Event) {
		if e.Bytes > 0 && e.Total == int64(len(data)) {
			progress = true
		}
	})
	if err != nil || !progress || e.Detail != dst || e.Total != int64(len(data)) {
		t.Fatal(e.Stage, e.Detail, err)
	}
	var result store.Result
	if json.Unmarshal(e.ResultJSON, &result) != nil || result.ResumedFrom != 65000 || result.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatal(result)
	}
	if _, err := saveRestoreImage(ctx, cache, img, dir, nil); err != nil || gets != 2 {
		t.Fatal("reuse", err, gets)
	}
	failDigest = true
	bad := t.TempDir()
	if _, err := saveRestoreImage(ctx, cache, img, bad, nil); err == nil {
		t.Fatal("digest mismatch published")
	}
	if _, err := os.Stat(filepath.Join(bad, filepath.Base(img.URL))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := testBackend(t).Run(ctx, uiapi.Request{System: "ios", Action: "ios.download", Version: "27.0", ID: "24A435"}, nil); err == nil {
		t.Fatal("RC build accepted as stable")
	}
}
