package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/TheKingDevs/tamk/internal/delivery/cli"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

func main() {
	// One signal-aware context for the whole CLI so Ctrl+C cancels
	// builds, downloads and servers instead of killing mid-write.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	cmd := cli.NewRootCmd()
	if err := cmd.ExecuteContext(ctx); err != nil {
		logger.Error(fmt.Sprintf("Fatal error: %v", err))
		os.Exit(1)
	}
}
