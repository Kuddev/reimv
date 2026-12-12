package nativeios

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Kuddev/sinapis/internal/iosbuild"
)

type cryptexFixtureReader struct {
	*memAPFSVolume
	tree map[string][]iosbuild.RemoteFile
}

func (m cryptexFixtureReader) ReadDir(ctx context.Context, name string) ([]iosbuild.RemoteFile, error) {
	return m.tree[name], ctx.Err()
}

func TestCryptexVolumePreservesGuestNamesModesAndAliases(t *testing.T) {
	for _, test := range []string{"ok", "short", "missing", "bad-link", "special", "duplicate", "cancel"} {
		t.Run(test, func(t *testing.T) {
			img := cryptexFixtureReader{newMemAPFSVolume(), map[string][]iosbuild.RemoteFile{
				"/":    {{Name: "usr", Mode: 0040755}, {Name: "alias", Mode: 0120777}},
				"/usr": {{Name: "CON", Mode: 0100755, Size: 3}, {Name: "con", Mode: 0100644}},
			}}
			img.files["/usr/CON"] = []byte("abc")
			img.files["/usr/con"] = nil
			img.symlinks["/alias"] = "usr/CON"
			v := cryptexVolume{target: "/mnt1/System/Cryptexes/App", contentBytes: 3, files: 2}
			var p InstallPayload
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch test {
			case "short":
				img.files["/usr/CON"] = []byte("ab")
			case "missing":
				img.tree["/usr"] = img.tree["/usr"][:1]
			case "bad-link":
				img.symlinks["/alias"] = "/missing"
			case "special":
				img.tree["/"][1].Mode = 0010600
			case "duplicate":
				p.Directories = []GuestDirectory{{Path: v.target}}
			case "cancel":
				cancel()
			}
			stage := t.TempDir()
			modes, err := v.extract(ctx, img, stage, &p, "old-target")
			if test != "ok" {
				if err == nil || test == "cancel" && !errors.Is(err, context.Canceled) {
					t.Fatal("invalid result", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := iosbuild.CheckGuestFiles(ctx, filepath.Dir(stage), p.Files); err != nil {
				t.Fatal(err)
			}
			if p.Files[0].Target != v.target+"/usr/CON" || p.Files[0].Mode != 0755 || p.Files[1].Bytes != 0 ||
				p.Files[1].Target != v.target+"/usr/con" || modes[v.target+"/usr"] != 0755 ||
				p.Directories[0].ReplaceSymlinkTarget != "old-target" || p.Aliases[0].Target != "usr/CON" {
				t.Fatal(p, modes)
			}
			entries, err := os.ReadDir(stage)
			if err != nil || len(entries) != 2 || entries[0].Name() != "00000" || entries[1].Name() != "00001" {
				t.Fatal(entries, err)
			}
		})
	}
}

func TestCryptexExtractionRejectsInvalidSources(t *testing.T) {
	root := t.TempDir()
	o := CryptexExtractionOptions{Kind: "app", Helper: filepath.Join(root, "missing"), Image: filepath.Join(root, "app.dmg"), Output: filepath.Join(root, "app.json")}
	if err := os.WriteFile(o.Image, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractCryptex(t.Context(), o); err == nil || !strings.Contains(err.Error(), "APFS") {
		t.Fatal(err)
	}
	if err := os.Truncate(o.Image, cryptex23G90().AppOS.Bytes); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractCryptex(t.Context(), o); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatal(err)
	}
	o.Kind = "system"
	if v, err := o.volume(); err != nil || v.digest != systemOS23G90SHA256 {
		t.Fatal(v, err)
	}
	for _, h := range []string{"bad", strings.Repeat("a", 64), cryptex23G90().SystemOS.SHA256} {
		o.SHA256 = h
		if _, err := o.volume(); err == nil {
			t.Fatal("accepted invalid raw hash", h)
		}
	}
	if _, err := os.Lstat(o.Output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestCryptexSystemOSLayout(t *testing.T) {
	helper, image := os.Getenv("SINAPIS_TEST_APFS_HELPER"), os.Getenv("SINAPIS_TEST_SYSTEMOS")
	if helper == "" || image == "" {
		t.Skip("requires SINAPIS_TEST_APFS_HELPER and unpacked SINAPIS_TEST_SYSTEMOS")
	}
	ctx := t.Context()
	v, err := (CryptexExtractionOptions{Kind: "system"}).volume()
	if err != nil {
		t.Fatal(err)
	}
	if err := v.verify(ctx, image); err != nil {
		t.Fatal(err)
	}
	img, err := iosbuild.OpenAPFSImage(ctx, helper, image, false)
	if err != nil {
		t.Fatal(err)
	}
	var p InstallPayload
	modes, planErr := v.plan(ctx, img, "system", &p, "")
	if err := errors.Join(planErr, img.Close()); err != nil {
		t.Fatal(err)
	}
	if len(modes) != 846 || len(p.Aliases) != 2 || len(p.Files) != 2100 {
		t.Fatal(len(modes), len(p.Aliases), len(p.Files))
	}
}

func TestCryptexAppOSMergePublishesOnce(t *testing.T) {
	helper, image := os.Getenv("SINAPIS_TEST_APFS_HELPER"), os.Getenv("SINAPIS_TEST_APPOS")
	if helper == "" || image == "" {
		t.Skip("requires SINAPIS_TEST_APFS_HELPER and SINAPIS_TEST_APPOS")
	}
	dir := t.TempDir()
	o := CryptexExtractionOptions{Kind: "app", Helper: helper, Image: image,
		Output: filepath.Join(dir, "merged.json"), BaseManifest: filepath.Join(dir, "base.json"), ReplaceLink: "../captured"}
	content := []byte("fixture")
	hash := sha256.Sum256(content)
	f := iosbuild.GuestFile{Source: "original", Target: "/mnt1/usr/fixture", SHA256: hex.EncodeToString(hash[:]), Bytes: int64(len(content)), Mode: 0644}
	if err := os.WriteFile(filepath.Join(dir, f.Source), content, 0600); err != nil {
		t.Fatal(err)
	}
	base := InstallPayload{Schema: 1, Model: "iPhone17,3", Version: "26.6.2", Build: "23G90", Files: []iosbuild.GuestFile{f}}
	if err := writeJSON(o.BaseManifest, base); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	done := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := ExtractCryptex(ctx, o)
			done <- err
		}()
	}
	if a, b := <-done, <-done; (a == nil) == (b == nil) {
		t.Fatal("expected exactly one publisher", a, b)
	}
	var got InstallPayload
	if err := readJSONLimit(o.Output, &got, 32<<20); err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 1098 || got.Files[0] != f || len(got.Directories) != 148 || got.Directories[0].ReplaceSymlinkTarget != o.ReplaceLink {
		t.Fatal("invalid merged payload")
	}
	if err := iosbuild.CheckGuestFiles(ctx, dir, got.Files); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 4 {
		t.Fatal("leaked staging files", entries, err)
	}
}

// Optional integration with a private 23G90 AppOS and a disposable blank APFS copy.
func TestCryptexAppOSOfflineRoundTrip(t *testing.T) {
	helper, image, fixture := os.Getenv("SINAPIS_TEST_APFS_HELPER"), os.Getenv("SINAPIS_TEST_APPOS"), os.Getenv("SINAPIS_TEST_APFS_IMAGE")
	if helper == "" || image == "" || fixture == "" {
		t.Skip("requires SINAPIS_TEST_APFS_HELPER, SINAPIS_TEST_APPOS and a blank SINAPIS_TEST_APFS_IMAGE")
	}
	ctx, dir := t.Context(), t.TempDir()
	o := CryptexExtractionOptions{Kind: "app", Helper: helper, Image: image, Output: filepath.Join(dir, "app.json")}
	start := time.Now()
	got, err := ExtractCryptex(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if got.Files != 1097 || got.Directories != 148 || got.Bytes != 12175619 || got.Aliases != 0 {
		t.Fatal(got)
	}
	t.Log("extract + verify", time.Since(start))
	var p InstallPayload
	if err := readJSONLimit(got.Manifest, &p, 32<<20); err != nil {
		t.Fatal(err)
	}
	if err := checkInstallComponents(p); err == nil {
		t.Fatal("partial payload accepted as complete")
	}
	disk := filepath.Join(dir, "scratch.apfs")
	src, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	out, err := os.OpenFile(disk, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(out, src)
	if err := errors.Join(copyErr, out.Close()); err != nil {
		t.Fatal(err)
	}
	open := func(ctx context.Context, file string, writable bool, _ iosbuild.GPTPartition, _ uint32) (OfflineAPFSVolume, error) {
		return iosbuild.OpenAPFSImage(ctx, helper, file, writable)
	}
	start = time.Now()
	n, err := InstallPayloadOffline(ctx, disk, dir, p, OfflineVolumeMap{Volumes: map[string]uint32{"/mnt1": 0}}, open, nil)
	if err != nil || n != got.Bytes {
		t.Fatal(n, err)
	}
	t.Log("offline write + verify + close", time.Since(start))
	start = time.Now()
	check, err := iosbuild.OpenAPFSImage(ctx, helper, disk, false)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Abort()
	for _, f := range p.Files {
		_, rel, _ := splitMountPrefix(f.Target)
		info, err := check.Stat(ctx, rel)
		if err != nil || info.Mode&07777 != f.Mode || info.Size != uint64(f.Bytes) {
			t.Fatal(rel, info, err)
		}
		if match, err := checkOfflineExistingFile(ctx, check, rel, f); err != nil || !match {
			t.Fatal(rel, err)
		}
	}
	if err := check.Close(); err != nil {
		t.Fatal(err)
	}
	t.Log("read-only reopen + verify", time.Since(start))
}
