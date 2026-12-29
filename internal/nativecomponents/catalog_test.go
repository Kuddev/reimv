package nativecomponents

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/store"
)

func tarGzData(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0755,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLinuxPackagesAndReleaseBaseOverride(t *testing.T) {
	old := linuxEnginePin
	t.Cleanup(func() { linuxEnginePin = old })
	for _, pin := range []string{"", "broken", "x:100:foo", "x:0:" + strings.Repeat("a", 64)} {
		linuxEnginePin = pin
		if packages := LinuxPackages(); len(packages) != 1 || packages[0].ID != "ios-boot-roms" {
			t.Fatalf("unverified engine for %q: %+v", pin, packages)
		}
	}
	linuxEnginePin = "0.1.9-rc.5:12345:" + strings.Repeat("a", 64)
	t.Setenv("SINAPIS_RELEASE_BASE_URL", "")
	engine := LinuxPackages()[0]
	if !slices.Contains(engine.Required, "fastqvm") || !slices.Contains(engine.Required, "restore-tools/sinapis-restore-core") ||
		engine.Sources[0].Artifact.URLs[0] != "https://github.com/Kuddev/reimv/releases/download/v0.1.9-rc.5/reimv-engine-0.1.9-rc.5-linux-amd64.tar.gz" {
		t.Fatalf("wrong release layout: %+v", engine)
	}
	t.Setenv("SINAPIS_RELEASE_BASE_URL", "https://mirror.example.test/sinapis")
	pkgs := PackagesFor("linux", "amd64")
	if len(pkgs) != 2 {
		t.Fatalf("expected 2 linux packages (engine + roms), got %d", len(pkgs))
	}
	if pkgs[0].ID != "ios-engine" || pkgs[0].Platform != "linux-amd64" {
		t.Fatalf("unexpected linux engine package: %+v", pkgs[0])
	}
	if !strings.HasPrefix(pkgs[0].Sources[0].Artifact.URLs[0], "https://mirror.example.test/sinapis/") {
		t.Fatalf("expected SINAPIS_RELEASE_BASE_URL override, got %v", pkgs[0].Sources[0].Artifact.URLs)
	}
	if len(PackagesFor("windows", "amd64")) != 3 {
		t.Fatalf("expected 3 windows packages, got %d", len(PackagesFor("windows", "amd64")))
	}
	if PackagesFor("darwin", "arm64") != nil {
		t.Fatal("expected nil for unsupported native catalog platform")
	}
}

// Release CI exercises the exact launcher pin with the normal verified
// download, extraction and reuse path. No GitHub upload is needed first.
func TestLinuxReleaseArchive(t *testing.T) {
	archive := os.Getenv("REIMV_TEST_LINUX_ENGINE")
	if archive == "" {
		t.Skip("set REIMV_TEST_LINUX_ENGINE and link the matching linuxEnginePin")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+filepath.Base(archive) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, archive)
	}))
	defer srv.Close()
	t.Setenv("SINAPIS_RELEASE_BASE_URL", srv.URL)
	pkg := LinuxPackages()[0]
	if pkg.ID != "ios-engine" {
		t.Fatal("missing Linux release pin")
	}
	cache, err := store.New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	installer := Installer{Root: t.TempDir(), Cache: cache}
	for _, reuse := range []bool{false, true} {
		result, err := installer.Ensure(t.Context(), pkg, nil)
		if err != nil || result.Reused != reuse {
			t.Fatalf("installation (reuse=%t): %+v %v", reuse, result, err)
		}
		for _, exe := range []string{"fastqvm", "qemu-img", "restore-tools/sinapis-restore-core"} {
			info, err := os.Stat(filepath.Join(result.Directory, exe))
			if err != nil || info.Mode()&0100 == 0 {
				t.Fatalf("not executable after install: %s (%v)", exe, err)
			}
		}
	}
}

func TestInstallerUnpacksTarGzPackage(t *testing.T) {
	bin := []byte("#!/bin/sh\necho ok\n")
	lib := []byte("ELF-fake-reims")
	hash := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	manifest, err := json.Marshal(map[string]any{
		"schema":   1,
		"platform": "linux-amd64",
		"files": map[string]string{
			"fastqvm":                hash(bin),
			"lib/libreims_vgpu_c.so": hash(lib),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	archive := tarGzData(t, map[string][]byte{
		"./fastqvm":                bin,
		"./lib/libreims_vgpu_c.so": lib,
		"./manifest.json":          manifest,
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	cache, err := store.New(filepath.Join(t.TempDir(), "cache"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	installer := Installer{Root: filepath.Join(t.TempDir(), "components"), Cache: cache}
	pkg := Package{
		ID:       "ios-engine",
		Platform: "linux-amd64",
		Required: []string{"manifest.json", "fastqvm", "lib/libreims_vgpu_c.so"},
		Sources: []Source{{
			Artifact: store.Artifact{
				ID:     "ios-engine-linux-test",
				Name:   "engine.tar.gz",
				Size:   int64(len(archive)),
				SHA256: hash(archive),
				URLs:   []string{srv.URL + "/engine.tar.gz"},
			},
		}},
	}
	res, err := installer.Ensure(context.Background(), pkg, nil)
	if err != nil {
		t.Fatalf("tar.gz install failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(res.Directory, "lib", "libreims_vgpu_c.so"))
	if err != nil || !bytes.Equal(got, lib) {
		t.Fatalf("installed library mismatch: err=%v got=%q", err, got)
	}
}
