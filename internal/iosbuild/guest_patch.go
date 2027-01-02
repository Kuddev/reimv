package iosbuild

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// GuestPatchOptions selects one of the pinned helper's post-restore operations.
type GuestPatchOptions struct {
	Helper, Component, Version, Input, Output, Donor string
}

func supportedNativeGuestVersion(version string) bool {
	return version == "26.6.2" || version == "27.0.1"
}

func GuestPatchCommand(ctx context.Context, o GuestPatchOptions) (*exec.Cmd, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !supportedNativeGuestVersion(o.Version) {
		return nil, errors.New("native guest preparation requires iOS 26.6.2 or 27.0.1")
	}
	var args []string
	switch o.Component {
	case "preboot":
		args = []string{"patch-preboot", "--donor", o.Donor}
	case "launchd":
		if o.Donor != "" {
			return nil, errors.New("launchd preparation does not accept a donor")
		}
		args = []string{"patch-launchd"}
	case "seputil", "launchd-cache-loader", "mobileactivationd":
		if o.Donor != "" {
			return nil, errors.New("guest executable preparation does not accept a donor")
		}
		args = []string{"patch-guest-executable", "--component", o.Component}
	default:
		return nil, fmt.Errorf("unsupported native guest component %q", o.Component)
	}
	inputs := []string{o.Helper, o.Input}
	if o.Component == "preboot" {
		inputs = append(inputs, o.Donor)
	}
	for _, name := range append(inputs, o.Output) {
		if !filepath.IsAbs(name) || strings.ContainsAny(name, "\x00\r\n") {
			return nil, errors.New("guest preparation paths must be absolute")
		}
	}
	for _, name := range inputs {
		if info, err := os.Stat(name); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, fmt.Errorf("native guest preparation input unavailable: %s", name)
		}
	}
	if _, err := os.Lstat(o.Output); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("guest preparation output must be a new file")
	}
	if info, err := os.Stat(filepath.Dir(o.Output)); err != nil || !info.IsDir() {
		return nil, errors.New("guest preparation output directory unavailable")
	}
	// The dedicated launchd subcommand only accepts the file options.
	if o.Component != "launchd" {
		args = append(args, "--target-os", o.Version)
	}
	args = append(args, "--input", o.Input, "--output", o.Output)
	cmd := exec.CommandContext(ctx, o.Helper, args...)
	hideProcessWindow(cmd)
	cmd.Dir = filepath.Dir(o.Output)
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

func RunGuestPatch(ctx context.Context, o GuestPatchOptions, emit func(FirmwareProgress)) error {
	return runFirmwareProcess(ctx, func(ctx context.Context) (*exec.Cmd, error) { return GuestPatchCommand(ctx, o) }, emit)
}

// DyldPatchOptions runs version-specific shared-cache boot and framebuffer
// transformations (required for iOS 27's dyld_shared_cache chunks).
type DyldPatchOptions struct {
	Helper, Directory, Version string
}

func DyldPatchCommand(ctx context.Context, o DyldPatchOptions) (*exec.Cmd, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !supportedNativeGuestVersion(o.Version) {
		return nil, errors.New("native dyld preparation requires iOS 26.6.2 or 27.0.1")
	}
	for _, name := range []string{o.Helper, o.Directory} {
		if !filepath.IsAbs(name) || strings.ContainsAny(name, "\x00\r\n") {
			return nil, errors.New("dyld preparation paths must be absolute")
		}
	}
	if info, err := os.Stat(o.Helper); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, fmt.Errorf("native dyld helper unavailable: %s", o.Helper)
	}
	if info, err := os.Stat(o.Directory); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("shared-cache directory unavailable: %s", o.Directory)
	}
	cmd := exec.CommandContext(ctx, o.Helper, "patch-dyld", "--directory", o.Directory, "--target-os", o.Version)
	hideProcessWindow(cmd)
	cmd.Dir = o.Directory
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

func RunDyldPatch(ctx context.Context, o DyldPatchOptions, emit func(FirmwareProgress)) error {
	return runFirmwareProcess(ctx, func(ctx context.Context) (*exec.Cmd, error) { return DyldPatchCommand(ctx, o) }, emit)
}
