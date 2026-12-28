package rangezip

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestRetryHEADAndTail(t *testing.T) {
	var heads, gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"one"`)
		if r.Method == http.MethodHead && heads.Add(1) == 1 {
			// Close before headers on a fresh connection.
			panic(http.ErrAbortHandler)
		}
		if r.Method == http.MethodGet {
			if gets.Add(1) == 1 {
				w.Header().Set("Content-Length", "6")
				w.Header().Set("Content-Range", "bytes 0-5/6")
				w.WriteHeader(206)
				io.WriteString(w, "ab")
				return
			}
			if r.Header.Get("Range") != "bytes=2-5" || r.Header.Get("If-Match") != `"one"` {
				t.Error("unbound retry", r.Header)
			}
		}
		http.ServeContent(w, r, "fixture.zip", time.Time{}, strings.NewReader("abcdef"))
	}))
	defer srv.Close()
	src, err := Open(t.Context(), srv.Client(), srv.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	if heads.Load() != 2 || gets.Load() != 2 || src.Requests() != 2 || string(src.tailData) != "abcdef" {
		t.Fatalf("HEAD=%d GET=%d requests=%d tail=%s", heads.Load(), gets.Load(), src.Requests(), src.tailData)
	}
}

func TestRetryRequiresMatchingEntityAndRange(t *testing.T) {
	for _, fault := range []string{"weak", "absent", "missing on retry", "changed", "wrong range", "duplicate range", "412", "ignored"} {
		t.Run(fault, func(t *testing.T) {
			tag := `"one"`
			if fault == "weak" {
				tag = `W/"one"`
			} else if fault == "absent" {
				tag = ""
			}
			var gets atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h := w.Header()
				if tag != "" {
					h.Set("ETag", tag)
				}
				if gets.Add(1) == 1 {
					h.Set("Content-Length", "6")
					h.Set("Content-Range", "bytes 1-6/8")
					w.WriteHeader(206)
					io.WriteString(w, "ab")
					return
				}
				if r.Header.Get("Range") != "bytes=3-6" || r.Header.Get("If-Match") != `"one"` {
					t.Error("unbound retry", r.Header)
				}
				h.Set("Content-Range", "bytes 3-6/8")
				switch fault {
				case "missing on retry":
					h.Del("ETag")
				case "changed":
					h.Set("ETag", `"two"`)
				case "wrong range":
					h.Set("Content-Range", "bytes 2-5/8")
				case "duplicate range":
					h.Add("Content-Range", "bytes 2-5/8")
				case "ignored":
					w.WriteHeader(200)
					return
				case "412":
					w.WriteHeader(412)
					return
				}
				w.WriteHeader(206)
				io.WriteString(w, "XXXX")
			}))
			defer srv.Close()
			src := &Source{client: srv.Client(), url: srv.URL, size: 8, etag: tag, requests: new(atomic.Int64)}
			var dst bytes.Buffer
			err := src.FetchToWriter(t.Context(), 1, 6, &dst, nil)
			want := int32(2)
			if fault == "weak" || fault == "absent" {
				want = 1
			}
			if err == nil || errors.Is(err, ErrRangeUnsupported) || gets.Load() != want || dst.String() != "ab" {
				t.Fatalf("GET=%d dst=%q err=%v", gets.Load(), dst.String(), err)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type timeoutBody struct{}

func (timeoutBody) Read(p []byte) (int, error) {
	return copy(p, "ab"), &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
}

type timeoutWriter struct{}

func (timeoutWriter) Write([]byte) (int, error) { return 0, os.ErrDeadlineExceeded }

func TestRetryBudgetAndRedaction(t *testing.T) {
	const raw = "https://someone:passcode@localhost/a.ipsw?private=secret#fragment"
	for _, mode := range []string{"head", "exhausted", "cancel", "write"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var calls int
				client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if mode == "head" || calls > 1 {
						return nil, &net.OpError{Op: "read", Net: raw, Err: os.ErrDeadlineExceeded}
					}
					h := make(http.Header)
					h.Set("ETag", `"one"`)
					h.Set("Content-Range", "bytes 1-6/8")
					return &http.Response{StatusCode: 206, Header: h, ContentLength: 6, Body: io.NopCloser(timeoutBody{})}, nil
				})}
				src := &Source{client: client, url: raw, size: 8, etag: `"one"`, requests: new(atomic.Int64)}
				var err error
				var progress int64
				start := time.Now()
				switch mode {
				case "head":
					_, err = Open(ctx, client, raw, false)
				case "write":
					err = src.FetchToWriter(ctx, 1, 6, timeoutWriter{}, nil)
					if !errors.Is(err, os.ErrDeadlineExceeded) || calls != 1 || time.Since(start) != 0 {
						t.Fatal("retried local failure", calls, err)
					}
					return
				default:
					if mode == "cancel" {
						time.AfterFunc(10*time.Millisecond, cancel)
					}
					err = src.FetchToWriter(ctx, 1, 6, io.Discard, func(n int64) { progress += n })
					if progress != 2 {
						t.Fatal("progress", progress)
					}
					if mode == "cancel" {
						if !errors.Is(err, context.Canceled) || calls != 1 || time.Since(start) != 10*time.Millisecond {
							t.Fatal("backoff ignored cancellation", calls, err)
						}
						return
					}
				}
				if !errors.Is(err, os.ErrDeadlineExceeded) || calls != 3 || time.Since(start) <= 0 || time.Since(start) > 2*time.Second {
					t.Fatal("invalid retry budget", calls, time.Since(start), err)
				}
				for _, secret := range []string{"someone", "passcode", "private", "secret", "fragment"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatal("leaked URL", err)
					}
				}
				want := []string{"https://localhost/a.ipsw", "i/o timeout", fmt.Sprintf("%d/%d", calls, maxAttempts)}
				if mode == "exhausted" {
					want = append(want, "bytes=1-6", "偏移 3", "进度 2/6")
				}
				for _, text := range want {
					if !strings.Contains(err.Error(), text) {
						t.Fatalf("missing %s: %v", text, err)
					}
				}
			})
		})
	}
}
