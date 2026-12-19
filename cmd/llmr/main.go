package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"llmr.local/internal/command"
	"llmr.local/internal/experiment"
	"os"
	"os/signal"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "bench" {
		experiment.Main(nil)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := command.Run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
