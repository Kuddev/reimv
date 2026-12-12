package nativeios

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Kuddev/sinapis/internal/iosbuild"
)

const (
	graphicsDriver       = "AppleParavirtGPUMetalIOGPUFamily"
	graphicsPlugin       = "libAppleParavirtCompilerPluginIOGPUFamily.dylib"
	graphicsRoot         = "/System/Library/Extensions/" + graphicsDriver + ".bundle/"
	graphicsPluginMember = "VPhone.bundle/Contents/Resources/guest-resources/" + graphicsPlugin
)

type GraphicsOptions struct {
	Image, Helper, Resources, Directory string
	Signer, BaseManifest                string
}

// GraphicsStage describes local signing inputs, not a signed install payload.
type GraphicsStage struct {
	Bundle          string            `json:"bundle"`
	CloudBuild      string            `json:"cloud_build"`
	VolumeSHA256    string            `json:"volume_sha256"`
	ResourcesSHA256 string            `json:"resources_sha256"`
	Hashes          map[string]string `json:"input_sha256"`
	Bytes           int64             `json:"bytes"`
	SignedBundle    string            `json:"signed_bundle,omitempty"`
	Manifest        string            `json:"manifest,omitempty"`
}

type graphicsMember struct {
	name string
	size int64
	mode os.FileMode
	sum  string
}

type graphicsSource struct {
	image, resources, plugin graphicsMember
	files                    []graphicsMember
}

// Pinned stock cloudOS 26.4 APFS and the matching VPhone release.
// See docs/arch/native-guest-preparation.md for the separate AEA digest.
func graphics23E5207q() graphicsSource {
	return graphicsSource{
		image:     graphicsMember{"094-39278-029.dmg", 1373634560, 0, "106cbaadc70f841ff23670a3850fec93887f37a6fa060d34fa1f749c60b45402"},
		resources: graphicsMember{"VPhone-2.17.1.zip", 43422675, 0, "3aa6b4e97278b2fa4d0cede80569f135316310d69daf75ecd5a4ccfdd0b317e9"},
		plugin:    graphicsMember{graphicsPlugin, 100704, 0755, "033c8d9d780863803ea7606c40c6bc738f82dd76bfc3b4a21270b9862810802a"},
		files: []graphicsMember{
			{"Info.plist", 1001, 0644, "285a9fd4c67852450bf13631f1319b3b25c920d6a90f4b867b9b6edbcd8a73aa"},
			{graphicsDriver, 508768, 0755, "29ba36c7bc87d82c40fa1cecdf357e7a383fa70eb46df0d75869f5ac562aedbc"},
			{"_CodeSignature/CodeResources", 2467, 0644, "3c727b0f043e463c0227db49cef54c5567715986d08a46c98923c9bb73585e5a"},
		},
	}
}

func (f graphicsMember) verify(ctx context.Context, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != f.size {
		return fmt.Errorf("expected %s: %d bytes", f.name, f.size)
	}
	n, hash, err := digestFile(ctx, path)
	if err != nil {
		return err
	}
	if n != f.size || hash != f.sum {
		return fmt.Errorf("graphics input SHA-256 mismatch: %s", f.name)
	}
	return nil
}

func StageGraphics(ctx context.Context, o GraphicsOptions) (GraphicsStage, error) {
	return graphics23E5207q().stage(ctx, o, func() (OfflineAPFSVolume, error) {
		return iosbuild.OpenAPFSImage(ctx, o.Helper, o.Image, false)
	})
}

func (s graphicsSource) stage(ctx context.Context, o GraphicsOptions, open func() (OfflineAPFSVolume, error)) (GraphicsStage, error) {
	var empty GraphicsStage
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	for _, p := range []string{o.Image, o.Helper, o.Resources, o.Directory} {
		if !absolute(p) {
			return empty, errors.New("graphics staging requires absolute paths")
		}
	}
	if o.BaseManifest != "" && o.Signer == "" {
		return empty, errors.New("adding graphics to a payload requires a local signer")
	}
	if o.Signer != "" && !absolute(o.Signer) {
		return empty, errors.New("graphics signer must be an absolute path")
	}
	payload, err := readBulkManifest(o.Directory, o.BaseManifest)
	if err != nil {
		return empty, err
	}
	if err := s.resources.verify(ctx, o.Resources); err != nil {
		return empty, err
	}
	plugin, err := s.readPlugin(o.Resources)
	if err != nil {
		return empty, err
	}
	if err := s.image.verify(ctx, o.Image); err != nil {
		return empty, err
	}
	dir, err := os.MkdirTemp(o.Directory, "graphics-")
	if err != nil {
		return empty, err
	}
	done := false
	defer func() {
		if !done {
			_ = os.RemoveAll(dir)
		}
	}()
	result := GraphicsStage{
		Bundle: filepath.Join(dir, graphicsDriver+".bundle"), CloudBuild: "23E5207q",
		VolumeSHA256: s.image.sum, ResourcesSHA256: s.resources.sum, Hashes: map[string]string{},
	}
	if err := os.MkdirAll(filepath.Join(result.Bundle, "_CodeSignature"), 0700); err != nil {
		return empty, err
	}
	if err := result.put(ctx, s.plugin, plugin); err != nil {
		return empty, err
	}
	img, err := open()
	if err != nil {
		return empty, err
	}
	for _, f := range s.files {
		var data bytes.Buffer
		if _, err = img.ReadFile(ctx, graphicsRoot+f.name, &data, f.size); err != nil {
			break
		}
		if err = result.put(ctx, f, data.Bytes()); err != nil {
			break
		}
	}
	if err := errors.Join(err, img.Close()); err != nil {
		return empty, err
	}
	if o.Signer != "" {
		result.SignedBundle, err = signGraphics(ctx, dir, o.Signer, result.Bundle)
		if err != nil {
			return empty, err
		}
		if err := addGraphics(ctx, &payload, o.Directory, result.SignedBundle, o.Helper, signedGraphicsFiles()); err != nil {
			return empty, err
		}
		result.Manifest = dir + ".json"
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if err := writeJSON(filepath.Join(dir, "graphics.json"), result); err != nil {
		return empty, err
	}
	if result.Manifest != "" {
		if err := publishBulkManifest(ctx, dir, result.Manifest, payload); err != nil {
			return empty, err
		}
	}
	done = true
	return result, nil
}

func (s graphicsSource) readPlugin(name string) ([]byte, error) {
	z, err := zip.OpenReader(name)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	var found *zip.File
	for _, f := range z.File {
		if f.Name != graphicsPluginMember {
			continue
		}
		if found != nil || !f.Mode().IsRegular() || f.UncompressedSize64 != uint64(s.plugin.size) {
			return nil, errors.New("invalid or duplicate GPU compiler plugin")
		}
		found = f
	}
	if found == nil {
		return nil, errors.New("GPU compiler plugin missing")
	}
	in, err := found.Open()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(in, s.plugin.size+1))
	return data, errors.Join(err, in.Close())
}

func (r *GraphicsStage) put(ctx context.Context, f graphicsMember, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if int64(len(data)) != f.size || hex.EncodeToString(sum[:]) != f.sum {
		return fmt.Errorf("graphics member mismatch: %s", f.name)
	}
	dest := filepath.Join(r.Bundle, filepath.FromSlash(f.name))
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, f.mode)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	if err := errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	if err := f.verify(ctx, dest); err != nil {
		return err
	}
	r.Hashes[f.name] = f.sum
	r.Bytes += f.size
	return nil
}
