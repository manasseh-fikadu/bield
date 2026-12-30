//go:build linux

// Command bield-desktop sends a machine's screen to a browser as video. Bield
// starts it over SSH when an admin opens the machine's desktop, and it stops
// when its input ends (see package screen). docs/desktop.md says more.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/manasseh-fikadu/bield/internal/screen"
	"github.com/manasseh-fikadu/bield/internal/screen/x11"
	"github.com/manasseh-fikadu/bield/internal/screen/x264"
)

// version is set by the Dockerfile.
var version = "dev"

func main() {
	display := flag.String("display", os.Getenv("DISPLAY"), "the X `display` to send, such as :0")
	virtual := flag.Bool("virtual", false, "the display is a virtual desktop, which takes the size of the browser's view")
	say := flag.Bool("version", false, "say the version and stop")
	flag.Parse()
	if *say {
		fmt.Println(version)
		return
	}
	if err := run(*display, *virtual); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(display string, virtual bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	src, err := x11.Open(display, virtual)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	return screen.Run(ctx, src, x264.New, os.Stdin, os.Stdout)
}
