// Command voice-tutor is a profile-driven voice + vision AI tutor for Linux.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/vncsna/open-voice-tutor/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(ctx, os.Args[1:], cli.Deps{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Getenv: os.Getenv,
	})
	stop()
	os.Exit(code)
}
