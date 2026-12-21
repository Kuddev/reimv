//go:build studio

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Kuddev/reimv/internal/app"
)

func TestStudioCLISingle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shots", "shot.png")
	args := []string{"-scene", "deck", "-theme", "light", "-progress", "0", "-at", "3s", "-width", "1024", "-height", "720", "-scale", "2", "-out", path}
	err := run(args, func(o app.StudioOptions) error {
		if o.Scene != "deck" || o.Theme != "light" || o.Progress != 0 || o.At != 3*time.Second || o.Width != 1024 || o.Height != 720 || o.Scale != 2 {
			t.Fatalf("unexpected options: %+v", o)
		}
		return os.WriteFile(o.Output, []byte("single"), 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "single" {
		t.Fatalf("output: %q, %v", data, err)
	}
}

func TestStudioCLISequence(t *testing.T) {
	dir := t.TempDir()
	args := []string{"-out", filepath.Join(dir, "shot.png"), "-at", "3s", "-progress", "52", "-frames", "60", "-fps", "30", "-end-progress", "95"}
	i := 0
	err := run(args, func(o app.StudioOptions) error {
		if o.At != 3*time.Second+time.Duration(i)*time.Second/30 || o.Progress != 52+(43*i+29)/59 {
			t.Fatalf("frame %d: %+v", i, o)
		}
		i++
		return os.WriteFile(o.Output, []byte(fmt.Sprint(i)), 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 60 {
		t.Fatalf("got %d files, %v", len(files), err)
	}
	for n := 1; n <= 60; n++ {
		path := filepath.Join(dir, fmt.Sprintf("shot-%06d.png", n))
		if data, err := os.ReadFile(path); err != nil || string(data) != fmt.Sprint(n) {
			t.Fatalf("%s: %q, %v", path, data, err)
		}
	}
	if err := run(args, unexpectedRender(t)); err == nil {
		t.Fatal("accepted existing sequence")
	}
}

func TestStudioCLINoOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shot.png")
	err := run([]string{"-out", path}, func(o app.StudioOptions) error {
		// Simulate a competing writer after the preflight check.
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		return os.WriteFile(o.Output, []byte("new"), 0600)
	})
	if err == nil {
		t.Fatal("expected a collision error")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatalf("competing output: %q, %v", data, err)
	}
}

func TestStudioCLIInvalid(t *testing.T) {
	for _, args := range [][]string{
		{"-scene", "other"}, {"-theme", "auto"}, {"-progress", "101"}, {"-at", "-1s"},
		{"-scale", "0"}, {"-width", "579"}, {"-scale", "2", "-height", "1281"},
		{"-frames", "0"}, {"-fps", "0"}, {"-end-progress", "95"}, {"-out", "file.jpg"},
		{"-frames", "2", "-at", "9223372036854775807ns"}, {"extra"},
	} {
		if err := run(args, unexpectedRender(t)); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func unexpectedRender(t *testing.T) func(app.StudioOptions) error {
	return func(o app.StudioOptions) error {
		t.Fatalf("unexpected render: %+v", o)
		return nil
	}
}
