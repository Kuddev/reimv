package ipa

import (
	"archive/zip"
	"compress/flate"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Add incompressible media to a real development app without holding the
// resource in memory. The original seal will be replaced by the signer.
func largeDevelopmentIPA(b *testing.B, src, dst string) {
	z, err := zip.OpenReader(src)
	if err != nil {
		b.Fatal(err)
	}
	defer z.Close()
	out, err := os.Create(dst)
	if err != nil {
		b.Fatal(err)
	}
	defer out.Close()
	w := zip.NewWriter(out)
	var root string
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, ".app/Info.plist") && strings.Count(f.Name, "/") == 2 {
			root = strings.TrimSuffix(f.Name, "Info.plist")
		}
		if err := w.Copy(f); err != nil {
			b.Fatal(err)
		}
	}
	if root == "" {
		b.Fatal("no main app")
	}
	w.RegisterCompressor(zip.Deflate, func(dst io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(dst, flate.BestSpeed)
	})
	media, err := w.Create(root + "benchmark-media.bin")
	if err != nil {
		b.Fatal(err)
	}
	if _, err := io.CopyN(media, rand.NewChaCha8([32]byte{}), 50<<20); err != nil {
		b.Fatal(err)
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkLargeIPA(b *testing.B) {
	signer, src := os.Getenv("SINAPIS_TEST_RCODESIGN"), os.Getenv("SINAPIS_TEST_SIGN_IPA")
	if signer == "" || src == "" {
		b.Skip("requires rcodesign and a development IPA")
	}
	dir := b.TempDir()
	input, output := filepath.Join(dir, "large.ipa"), filepath.Join(dir, "signed.ipa")
	largeDevelopmentIPA(b, src, input)
	b.Run("Inspect", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := Inspect(input); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("InstallResign", func(b *testing.B) {
		f, err := os.Open(input)
		if err != nil {
			b.Fatal(err)
		}
		defer f.Close()
		b.ReportAllocs()
		for b.Loop() {
			dst, err := PrepareForInstall(b.Context(), f, Options{Signer: signer})
			if err != nil {
				b.Fatal(err)
			}
			if err := dst.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Resign", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			result, err := Prepare(b.Context(), input, output, Options{Signer: signer})
			if err != nil || !result.AdHocSigned {
				b.Fatal(err, result)
			}
			b.StopTimer()
			if err := os.Remove(output); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
	})
}
