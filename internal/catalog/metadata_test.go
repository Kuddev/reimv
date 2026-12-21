package catalog

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type metadataTransport func(*http.Request) (*http.Response, error)

func (f metadataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func probeVersions() []Version {
	image := Image{URL: "https://updates.cdn-apple.com/test_Restore.ipsw", Bytes: -1, Checksum: ChecksumMissing}
	return []Version{{ID: "offline", Image: image, PCC: image}}
}

func TestMetadataCachePerClientAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		httpClient := &http.Client{Transport: metadataTransport(func(req *http.Request) (*http.Response, error) {
			code := http.StatusOK
			if calls.Add(1) == 1 {
				code = http.StatusServiceUnavailable
			}
			return &http.Response{StatusCode: code, Header: http.Header{"Content-Length": {"42"}}}, nil
		})}
		client := New(httpClient)
		input := probeVersions()
		check := func(c *Client, wantCalls int32, size int64) {
			t.Helper()
			got, err := c.Metadata(context.Background(), input)
			if err != nil || len(got) != 1 || got[0].Bytes != size || got[0].PCC.Bytes != size || calls.Load() != wantCalls {
				t.Fatalf("calls=%d got=%+v err=%v", calls.Load(), got, err)
			}
			got[0].Bytes = 999
		}
		check(client, 1, -1)
		check(client, 2, 42)
		time.Sleep(metadataTTL - time.Second)
		check(client, 2, 42)
		check(New(httpClient), 3, 42)
		time.Sleep(time.Second)
		check(client, 4, 42)
		if input[0].Bytes != -1 {
			t.Fatal("modified input")
		}
	})
}

func TestMetadataSingleBudgetKeepsQueuedVersions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := New(&http.Client{Transport: metadataTransport(func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, req.Context().Err()
		})})
		var input []Version
		for i := range 12 {
			v := probeVersions()[0]
			v.URL = fmt.Sprintf("https://updates.cdn-apple.com/%d_Restore.ipsw", i)
			input = append(input, v)
		}
		start := time.Now()
		got, err := client.Metadata(context.Background(), input)
		if err != nil || len(got) != len(input) || time.Since(start) != metadataBudget {
			t.Fatalf("got %d versions after %v: %v", len(got), time.Since(start), err)
		}
		for i, v := range got {
			if v.URL != input[i].URL || v.ID != input[i].ID || v.Bytes != -1 || v.MetadataError == "" || v.PCC.MetadataError == "" {
				t.Fatalf("lost offline version or timeout: %+v", v)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := client.Metadata(ctx, input); !errors.Is(err, context.Canceled) {
			t.Fatalf("caller cancellation lost: %v", err)
		}
	})
}

func TestMetadataRangeSizeOnly(t *testing.T) {
	for _, code := range []int{200, 405, 501} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var calls atomic.Int32
			client := New(&http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				resp := &http.Response{Request: r, StatusCode: code, Header: make(http.Header)}
				if r.Method == http.MethodHead {
					if code == 200 {
						resp.Header.Set("Digest", "sha-256="+base64.StdEncoding.EncodeToString(make([]byte, 32)))
					}
					return resp, nil
				}
				if r.Method != http.MethodGet || r.Header.Get("Range") != "bytes=0-0" || r.Header.Get("Accept-Encoding") != "identity" {
					t.Errorf("unbounded request: %v", r)
				}
				resp.StatusCode = 206
				resp.Header.Set("Content-Type", "application/octet-stream")
				resp.Header.Set("Content-Range", "bytes 0-0/9000000000")
				resp.Header.Set("Content-Length", "1")
				resp.Header.Set("Content-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 32)))+":")
				resp.Body = io.NopCloser(strings.NewReader("P"))
				return resp, nil
			})})
			for range 2 {
				got, err := client.Metadata(context.Background(), probeVersions())
				if err != nil || len(got) != 1 || got[0].Bytes != 9000000000 || got[0].MetadataError != "" || calls.Load() != 2 {
					t.Fatalf("got=%+v err=%v calls=%d", got, err, calls.Load())
				}
				if code == 200 && got[0].SHA256 != strings.Repeat("0", 64) || code != 200 && got[0].Checksum != ChecksumMissing {
					t.Fatalf("partial digest used as image digest: %+v", got[0])
				}
			}
		})
	}
}

func TestMetadataRejectsUntrustedInputBeforeProbing(t *testing.T) {
	client := New(&http.Client{Transport: rejectTransport{t}})
	input := probeVersions()
	input[0].URL = "http://updates.cdn-apple.com/a_Restore.ipsw"
	input[0].PCC.URL = "https://other.test/a_Restore.ipsw"
	got, err := client.Metadata(context.Background(), input)
	if err != nil || len(got) != 1 || got[0].MetadataError == "" || got[0].PCC.MetadataError == "" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func TestMetadataRejectsUnsafeProbes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		head  bool
		alter func(*http.Response)
	}{
		{"forbidden", true, func(r *http.Response) { r.StatusCode = 403 }},
		{"invalid digest", true, func(r *http.Response) { r.Header.Set("Digest", "sha-256=broken") }},
		{"bad length", true, func(r *http.Response) { r.Header.Set("Content-Length", "-1") }},
		{"ignored range", false, func(r *http.Response) { r.StatusCode = 200 }},
		{"wrong interval", false, func(r *http.Response) { r.Header.Set("Content-Range", "bytes 1-1/100") }},
		{"overflow", false, func(r *http.Response) { r.Header.Set("Content-Range", "bytes 0-0/9223372036854775808") }},
		{"html", false, func(r *http.Response) { r.Header.Set("Content-Type", "text/html") }},
		{"encoded", false, func(r *http.Response) { r.Header.Set("Content-Encoding", "gzip") }},
		{"wrong origin", false, func(r *http.Response) { r.Request, _ = http.NewRequest("GET", "https://other.test/x_Restore.ipsw", nil) }},
		{"oversized body", false, func(r *http.Response) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.NewReader(strings.Repeat("x", 128))
			client := New(&http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
				resp := &http.Response{Request: r, StatusCode: 200, Header: make(http.Header)}
				if r.Method == http.MethodGet {
					if tc.head {
						t.Error("unexpected fallback")
					}
					resp.StatusCode = 206
					resp.Header.Set("Content-Range", "bytes 0-0/123")
					resp.Body = io.NopCloser(body)
				}
				if tc.head == (r.Method == http.MethodHead) {
					tc.alter(resp)
				}
				return resp, nil
			})})
			got, err := client.Metadata(context.Background(), probeVersions())
			if err != nil || len(got) != 1 || got[0].Bytes != -1 || got[0].MetadataError == "" {
				t.Fatalf("got=%+v err=%v", got, err)
			}
			if body.Len() < 126 || tc.name != "oversized body" && body.Len() != 128 {
				t.Errorf("read %d bytes", 128-body.Len())
			}
		})
	}
}
