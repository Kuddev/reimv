package main

import (
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPlatformAgent(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("guest platforms only")
	}
	s, err := platform(false)
	if err != nil || s.Hooks.Shutdown != nil {
		t.Fatal(err)
	}
	if v, err := s.Hooks.Version(t.Context()); err != nil || v.Version == "" {
		t.Fatal(v, err)
	}
	file := filepath.Join(t.TempDir(), "capture.jpg")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, image.NewGray(image.Rect(0, 0, 8, 4)), nil); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := readCapture(file, 7); err == nil {
		t.Fatal("oversized capture")
	}
	if shot, err := readCapture(file, 8); err != nil || shot.Width != 8 {
		t.Fatal(err)
	}
}
