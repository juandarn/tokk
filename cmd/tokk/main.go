// Command tokk is the CLI and, via `tokk daemon run`, the daemon.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/juandarn/tokk/internal/autostart"
	"github.com/juandarn/tokk/internal/client"
	"github.com/juandarn/tokk/internal/daemon"
	"github.com/juandarn/tokk/internal/socket"
)

func main() {
	args := os.Args[1:]
	if len(args) == 2 && args[0] == "daemon" && args[1] == "run" {
		os.Exit(runDaemon())
	}
	os.Exit(client.Run(args, os.Getenv, os.Stdout, os.Stderr))
}

func runDaemon() int {
	path, err := socket.Path(os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tokk daemon: %v\n", err)
		return 2
	}
	cfg, err := daemon.LoadConfig(os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tokk daemon: %v\n", err)
		return 2
	}
	l, err := socket.Listen(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tokk daemon: %v\n", err)
		return 1
	}
	release, err := autostart.HoldPID(autostart.PathsFor(path).Pid)
	if err != nil {
		l.Close()
		fmt.Fprintf(os.Stderr, "tokk daemon: %v\n", err)
		return 1
	}
	defer release()
	br, err := daemon.NewBrowser()
	if err != nil {
		l.Close()
		fmt.Fprintf(os.Stderr, "tokk daemon: %v\n", err)
		return 1
	}
	defer br.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(os.Stderr, "tokk daemon: listening on %s\n", path)
	if err := daemon.New(br, daemon.WithConfig(cfg)).Serve(ctx, l); err != nil {
		fmt.Fprintf(os.Stderr, "tokk daemon: %v\n", err)
		return 1
	}
	return 0
}
