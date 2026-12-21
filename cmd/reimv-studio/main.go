//go:build studio

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Kuddev/reimv/internal/app"
	"github.com/Kuddev/reimv/internal/design"
)

func main() {
	if err := run(os.Args[1:], app.RenderStudio); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "reimv-studio:", err)
		os.Exit(1)
	}
}

func run(args []string, render func(app.StudioOptions) error) error {
	scenes := []string{"install", "deck", "boot", "library", "scan", "connect", "checks", "about", "detail", "empty"}
	var opts app.StudioOptions
	fs := flag.NewFlagSet("reimv-studio", flag.ContinueOnError)
	fs.StringVar(&opts.Scene, "scene", "install", "scene: "+strings.Join(scenes, ", "))
	fs.StringVar(&opts.Theme, "theme", "dark", "light or dark")
	fs.StringVar(&opts.Output, "out", "shot.png", "new PNG path; sequences insert -000001, -000002, ...")
	fs.IntVar(&opts.Progress, "progress", 52, "initial progress (0–100)")
	fs.DurationVar(&opts.At, "at", 0, "initial scene time, e.g. 3s")
	fs.IntVar(&opts.Width, "width", design.WindowWidth, "logical width")
	fs.IntVar(&opts.Height, "height", design.WindowHeight, "logical height")
	fs.IntVar(&opts.Scale, "scale", 1, "pixel scale (1 or 2)")
	var frames, fps, end int
	fs.IntVar(&frames, "frames", 1, "number of PNG frames (1–999999)")
	fs.IntVar(&fps, "fps", 30, "frames per second of scene time")
	fs.IntVar(&end, "end-progress", 0, "last frame progress (0–100); defaults to -progress")
	if err := fs.Parse(args); err != nil {
		return err
	}
	hasEnd := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "end-progress" {
			hasEnd = true
		}
	})
	if !hasEnd {
		end = opts.Progress
	}
	ext := filepath.Ext(opts.Output)
	switch {
	case fs.NArg() != 0:
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case !slices.Contains(scenes, opts.Scene):
		return fmt.Errorf("unknown scene %q", opts.Scene)
	case opts.Theme != "light" && opts.Theme != "dark":
		return errors.New("-theme must be light or dark")
	case !strings.EqualFold(ext, ".png") || filepath.Base(opts.Output) == ext:
		return errors.New("-out must name a PNG file")
	case opts.Progress < 0 || opts.Progress > 100 || end < 0 || end > 100:
		return errors.New("progress must be between 0 and 100")
	case opts.Scale != 1 && opts.Scale != 2:
		return errors.New("-scale must be 1 or 2")
	case opts.Width < design.MinWidth || opts.Height < design.MinHeight || opts.Width > 4096/opts.Scale || opts.Height > 2560/opts.Scale:
		return fmt.Errorf("minimum logical size is %dx%d; maximum scaled size is 4096x2560", design.MinWidth, design.MinHeight)
	case frames < 1 || frames > 999999 || fps < 1 || fps > 1_000_000_000:
		return errors.New("-frames must be 1–999999 and -fps must be 1–1000000000")
	case frames == 1 && hasEnd:
		return errors.New("-end-progress requires multiple frames")
	case opts.At < 0 || opts.At > math.MaxInt64-time.Duration(frames-1)*time.Second/time.Duration(fps):
		return errors.New("scene times must fit in a non-negative duration")
	}

	path := func(i int) string {
		if frames == 1 {
			return opts.Output
		}
		return fmt.Sprintf("%s-%06d%s", strings.TrimSuffix(opts.Output, ext), i+1, ext)
	}
	// Catch collisions anywhere in a sequence before doing any rendering.
	for i := range frames {
		if _, err := os.Lstat(path(i)); err == nil {
			return fmt.Errorf("refusing to overwrite %q", path(i))
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	dir := filepath.Dir(opts.Output)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(dir, ".reimv-studio-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for i := range frames {
		frame := opts
		frame.Output = filepath.Join(tmp, "frame.png")
		frame.At += time.Duration(i) * time.Second / time.Duration(fps)
		if frames > 1 {
			last := frames - 1
			frame.Progress = int(math.Round(float64(opts.Progress*(last-i)+end*i) / float64(last)))
		}
		if err := render(frame); err != nil {
			return fmt.Errorf("render %q: %w", path(i), err)
		}
		if err := publish(frame.Output, path(i)); err != nil {
			return err
		}
		if err := os.Remove(frame.Output); err != nil {
			return err
		}
	}
	return nil
}

// A file created after preflight must not be truncated by the renderer or a rename.
func publish(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}
