package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/delivery/cli"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

func main() {
	// Guarantee a working TMPDIR for tamk and every tool it spawns.
	// Inside Termux there is no usable /tmp at the standard path, and a
	// scrubbed environment leaves TMPDIR unset, which sends Go, the JVM
	// and the kotlinc wrappers to that missing directory.
	config.EnsureTempEnv()

	// One signal-aware context for the whole CLI so Ctrl+C cancels
	// builds, downloads and servers instead of killing mid-write.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	cmd := cli.NewRootCmd()
	if err := cmd.ExecuteContext(ctx); err != nil {
		logger.Error(fmt.Sprintf("%v", err))
		os.Exit(1)
	}
}
