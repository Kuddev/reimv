package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"

	"github.com/Kuddev/mujica-ui/app"
	"github.com/Kuddev/mujica-ui/gfx"
	"github.com/Kuddev/reimv/internal/apiv1"
	desktop "github.com/Kuddev/reimv/internal/app"
	"github.com/Kuddev/reimv/internal/brand"
	"github.com/Kuddev/reimv/internal/cli"
	"github.com/Kuddev/reimv/internal/vm"
)

func main() {
	if err := brand.InitEnvironment(); err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 {
		prepareConsole()
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		if err := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "reimv:", err)
			os.Exit(1)
		}
		return
	}
	switch runtime.GOOS {
	case "linux":
		app.SetInterfaceFontFamily("Noto Sans, Noto Sans CJK SC")
	case "windows":
		app.SetInterfaceFontFamily("Segoe UI Variable, Microsoft YaHei UI")
	case "darwin":
		app.SetInterfaceFontFamily("")
	}
	backend := apiv1.NewClient("")
	defer backend.Close()
	m := desktop.New(backend)
	if root, err := vm.DefaultRoot(); err == nil {
		m.EnableReleaseNotes(root)
	}
	defer m.Close()
	var canvas gfx.Canvas
	config := m.Config()
	if err := app.RunApplication(func(application *app.Application) error {
		window, err := application.OpenWindow(config, &canvas)
		if err != nil {
			return err
		}
		m.SetWindowSizer(window.SetSize)
		m.SetMainWindow(window)
		m.SetWindowOpener(application.OpenWindow)
		return nil
	}); err != nil {
		log.Fatal(err)
	}
}
