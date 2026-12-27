package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/Kuddev/reimv/internal/brand"
	"github.com/Kuddev/reimv/internal/cli"
)

func main() {
	if err := brand.InitEnvironment(); err != nil {
		fmt.Fprintln(os.Stderr, "reimv:", err)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "reimv:", err)
		os.Exit(1)
	}
}
