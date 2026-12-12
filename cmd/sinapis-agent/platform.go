package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Kuddev/sinapis/internal/guest"
	"github.com/Kuddev/sinapis/internal/guestagent"
)

func command(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 2 * time.Second
	b, err := cmd.Output()
	if err != nil {
		return "", errors.New(filepath.Base(bin) + " failed")
	}
	return strings.TrimSpace(string(b)), nil
}

func platform(shutdown bool) (guestagent.Server, error) {
	var s guestagent.Server
	switch runtime.GOOS {
	case "linux":
		s.OS = "linux"
		s.Hooks.Version = func(ctx context.Context) (guest.SystemVersion, error) {
			v, err := command(ctx, "/usr/bin/uname", "-r")
			return guest.SystemVersion{Version: v}, err
		}
	case "darwin":
		s.OS = "macos"
		s.Hooks.Version = func(ctx context.Context) (guest.SystemVersion, error) {
			v, err := command(ctx, "/usr/bin/sw_vers", "-productVersion")
			if err != nil {
				return guest.SystemVersion{}, err
			}
			b, err := command(ctx, "/usr/bin/sw_vers", "-buildVersion")
			return guest.SystemVersion{Version: v, Build: b}, err
		}
		s.Hooks.Resolution = resolution
		s.Hooks.Screenshot = capture
		s.Hooks.Launch = launch
	default:
		return s, errors.New("supported guest systems are macOS and Linux")
	}
	if shutdown {
		s.Hooks.Shutdown = func(ctx context.Context) error { _, err := command(ctx, "/sbin/shutdown", "-h", "now"); return err }
	}
	return s, nil
}

func resolution(ctx context.Context) (guest.Resolution, error) {
	const script = `ObjC.import('AppKit'); const screen=$.NSScreen.screens.firstObject; const p=screen.convertRectToBacking(screen.frame).size; JSON.stringify({width:p.width,height:p.height})`
	data, err := command(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script)
	if err != nil {
		return guest.Resolution{}, err
	}
	var r guest.Resolution
	if json.Unmarshal([]byte(data), &r) != nil || r.Width <= 0 || r.Height <= 0 {
		return r, errors.New("no active desktop")
	}
	return r, nil
}

func launch(ctx context.Context, id string) (int64, error) {
	if _, err := command(ctx, "/usr/bin/open", "-b", id); err != nil {
		return 0, err
	}
	// The identifier is an argv element. Only the fixed script is evaluated.
	const script = `ObjC.import('AppKit'); function run(argv){ const apps=$.NSRunningApplication.runningApplicationsWithBundleIdentifier(argv[0]); return apps.count ? apps.firstObject.processIdentifier : 0 }`
	for range 8 {
		value, err := command(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script, id)
		if err != nil {
			return 0, err
		}
		if pid, err := strconv.ParseInt(value, 10, 64); err == nil && pid > 0 {
			return pid, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return 0, errors.New("LaunchServices did not report a process")
}

func capture(ctx context.Context, limit int) (guest.Screenshot, error) {
	var shot guest.Screenshot
	dir, err := os.MkdirTemp("", "sinapis-capture-")
	if err != nil {
		return shot, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "main.jpg")
	if _, err := command(ctx, "/usr/sbin/screencapture", "-x", "-D", "1", "-t", "jpg", file); err != nil {
		return shot, err
	}
	if _, err := command(ctx, "/usr/bin/sips", "-Z", strconv.Itoa(limit), file); err != nil {
		return shot, err
	}
	return readCapture(file, limit)
}

func readCapture(file string, limit int) (guest.Screenshot, error) {
	var shot guest.Screenshot
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return shot, errors.New("capture unavailable")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return shot, err
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil || max(cfg.Width, cfg.Height) > limit {
		return shot, errors.New("invalid captured image")
	}
	return guest.Screenshot{Width: cfg.Width, Height: cfg.Height, Bytes: len(b), Data: b, MIMEType: "image/jpeg"}, nil
}
