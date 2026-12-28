package iosbuild

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestRemoteZIPRetriesOnlyMissingBytes(t *testing.T) {
	payload := make([]byte, 1<<20)
	if _, err := rand.NewChaCha8([32]byte{7}).Read(payload); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"stored prefix timeout", "parallel chunk", "deflate"} {
		t.Run(mode, func(t *testing.T) {
			const chunk, split = 256 << 10, 70001
			var archive bytes.Buffer
			w := zip.NewWriter(&archive)
			method := uint16(zip.Store)
			if mode == "deflate" {
				method = zip.Deflate
			}
			f, err := w.CreateHeader(&zip.FileHeader{Name: "image.dmg", Method: method})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write(payload); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			data := archive.Bytes()
			local, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			start, err := local.File[0].DataOffset()
			if err != nil {
				t.Fatal(err)
			}
			end := start + int64(local.File[0].CompressedSize64) - 1
			if mode == "parallel chunk" {
				end = start + chunk - 1
			} else if mode == "stored prefix timeout" {
				start += chunk
			}
			var initial, resumed atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"one"`)
				switch r.Header.Get("Range") {
				case fmt.Sprintf("bytes=%d-%d", start, end):
					initial.Add(1)
					w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
					w.WriteHeader(206)
					_, _ = w.Write(data[start : start+split])
					if mode == "stored prefix timeout" {
						w.(http.Flusher).Flush()
						select {
						case <-r.Context().Done():
						case <-time.After(5 * time.Second):
							t.Error("timed out request left open")
						}
					}
					return // truncated response for parallel Store and Deflate
				case fmt.Sprintf("bytes=%d-%d", start+split, end):
					if r.Header.Get("If-Match") != `"one"` {
						t.Error("lost pin during retry")
					}
					resumed.Add(1)
				}
				http.ServeContent(w, r, "firmware.zip", time.Time{}, bytes.NewReader(data))
			}))
			defer srv.Close()
			client := srv.Client()
			if mode == "stored prefix timeout" {
				client.Timeout = time.Second
			}
			z, err := OpenRemoteZIP(t.Context(), client, srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			var done int64
			opts := RemoteExtractOptions{ChunkBytes: chunk, Concurrency: 2, Progress: func(_ string, n, total int64) {
				if n <= done || n > total || total != int64(len(payload)) {
					t.Errorf("replayed progress %d -> %d/%d", done, n, total)
				}
				done = n
			}}
			if mode == "stored prefix timeout" {
				opts.ResumeDir = t.TempDir()
				root, err := openResumeDir(opts.ResumeDir)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				prefix, err := z.storedPrefix(root, z.Reader.File[0])
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(opts.ResumeDir, prefix.name), payload[:chunk], 0600); err != nil {
					t.Fatal(err)
				}
			}
			files, err := z.ExtractSelected(t.Context(), t.TempDir(), func(string) bool { return true }, opts)
			if err != nil || len(files) != 1 || files[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256(payload)) {
				t.Fatal(files, err)
			}
			if initial.Load() != 1 || resumed.Load() != 1 || done != int64(len(payload)) {
				t.Fatalf("initial=%d resumed=%d progress=%d", initial.Load(), resumed.Load(), done)
			}
		})
	}
}
