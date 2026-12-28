package catalog

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func validateAppleURL(value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery {
		return errors.New("固件地址必须是无认证、无查询的 Apple HTTPS 地址")
	}
	if strings.ToLower(u.Hostname()) != "updates.cdn-apple.com" || (u.Port() != "" && u.Port() != "443") {
		return errors.New("固件地址不在已核实的 Apple 更新域名内")
	}
	if !strings.HasSuffix(u.Path, "_Restore.ipsw") && !strings.HasPrefix(u.Path, "/private-cloud-compute/") {
		return errors.New("固件地址不是已核实的 IPSW 或 PCC 下载路径")
	}
	return nil
}

// ValidateImageURL applies the same origin policy during preparation downloads.
func ValidateImageURL(value string) error { return validateAppleURL(value) }

func (c *Client) get(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	response, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("读取固定上游目录：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("读取固定上游目录：HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSourceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxSourceBytes {
		return nil, errors.New("固件目录超过 1 MiB 上限")
	}
	return body, nil
}

func (c *Client) metadataRequest(ctx context.Context, method, address string) (*http.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateAppleURL(address); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	if method == http.MethodGet {
		req.Header.Set("Range", "bytes=0-0")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.Request != nil && resp.Request.URL != nil {
		if err := validateAppleURL(resp.Request.URL.String()); err != nil {
			resp.Body.Close()
			return nil, err
		}
	}
	return resp, nil
}

func validImageHeaders(h http.Header) bool {
	if len(h.Values("Content-Type")) > 1 || len(h.Values("Content-Encoding")) > 1 || len(h.Values("Content-Length")) > 1 {
		return false
	}
	if encoding := h.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return false
	}
	if h.Get("Content-Type") == "" {
		return true
	}
	kind, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	switch kind {
	case "application/octet-stream", "binary/octet-stream", "application/zip", "application/x-zip-compressed", "application/x-ipsw":
		return err == nil
	}
	return false
}

// ImageMetadata probes one Apple restore image, without requiring a cloudOS pairing.
func (c *Client) ImageMetadata(ctx context.Context, address string) Image {
	return c.head(ctx, address)
}

func (c *Client) head(ctx context.Context, address string) Image {
	image := Image{URL: address, Bytes: -1, Checksum: ChecksumMissing}
	response, err := c.metadataRequest(ctx, http.MethodHead, address)
	if err != nil {
		image.MetadataError = err.Error()
		return image
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		if !validImageHeaders(response.Header) {
			image.MetadataError = "Apple 元数据的内容类型或编码无效"
			return image
		}
		hash, err := responseDigest(response.Header)
		if err != nil {
			image.MetadataError = err.Error()
			return image
		}
		if hash != "" {
			image.SHA256, image.Checksum = hash, ChecksumProvided
		}
		if length := response.Header.Get("Content-Length"); length != "" {
			n, err := strconv.ParseUint(length, 10, 63)
			if err != nil || n == 0 {
				image.MetadataError = "Apple 元数据的 Content-Length 无效"
			} else {
				image.Bytes = int64(n)
			}
			return image
		}
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		// HEAD is unavailable. A byte range may still provide the size.
	default:
		image.MetadataError = fmt.Sprintf("Apple 元数据返回 HTTP %d", response.StatusCode)
		return image
	}
	image.Bytes, err = c.rangeSize(ctx, address)
	if err != nil {
		image.MetadataError = err.Error()
	}
	return image
}

func (c *Client) rangeSize(ctx context.Context, address string) (int64, error) {
	resp, err := c.metadataRequest(ctx, http.MethodGet, address)
	if err != nil {
		return -1, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return -1, fmt.Errorf("Apple 范围探测返回 HTTP %d", resp.StatusCode)
	}
	h := resp.Header
	if !validImageHeaders(h) || resp.ContentLength > 1 || (h.Get("Content-Length") != "" && h.Get("Content-Length") != "1") {
		return -1, errors.New("Apple 范围探测的内容无效")
	}
	total, ok := strings.CutPrefix(h.Get("Content-Range"), "bytes 0-0/")
	n, err := strconv.ParseUint(total, 10, 63)
	if len(h.Values("Content-Range")) != 1 || !ok || err != nil || n == 0 {
		return -1, errors.New("Apple 范围探测的 Content-Range 无效")
	}
	// A partial response's Content-Digest is not a whole-image checksum.
	if _, err := responseDigest(h); err != nil {
		return -1, err
	}
	read, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 2))
	if err != nil || read != 1 {
		return -1, errors.New("Apple 范围探测未返回单字节")
	}
	return int64(n), nil
}

func responseDigest(header http.Header) (string, error) {
	found := ""
	for _, name := range []string{"Content-Digest", "Digest"} {
		for _, line := range header.Values(name) {
			for _, part := range strings.Split(line, ",") {
				algorithm, encoded, ok := strings.Cut(strings.TrimSpace(part), "=")
				if !ok || strings.ToLower(algorithm) != "sha-256" {
					continue
				}
				if name == "Content-Digest" {
					if !strings.HasPrefix(encoded, ":") || !strings.HasSuffix(encoded, ":") {
						return "", errors.New("Apple Content-Digest 的 SHA-256 格式无效")
					}
					encoded = strings.TrimSuffix(strings.TrimPrefix(encoded, ":"), ":")
				}
				digest, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil || len(digest) != 32 {
					return "", errors.New("Apple 元数据的 SHA-256 长度无效")
				}
				value := hex.EncodeToString(digest)
				if found != "" && found != value {
					return "", errors.New("Apple 元数据包含冲突的 SHA-256")
				}
				found = value
			}
		}
	}
	return found, nil
}
