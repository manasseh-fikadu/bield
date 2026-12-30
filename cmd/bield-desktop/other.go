//go:build !linux

// Command bield-desktop sends a machine's screen to a browser as video. It
// only runs on Linux.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "bield-desktop only runs on Linux")
	os.Exit(1)
}
