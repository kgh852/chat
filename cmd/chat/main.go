package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/kgh852/chat/internal/config"
	"github.com/kgh852/chat/internal/ops"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	switch {
	case len(args) == 0 || args[0] == "serve":
		return serve(ctx, getenv, out)
	case args[0] == "keygen":
		return keygen(out)
	default:
		return fmt.Errorf("unknown command %q, use serve or keygen", args[0])
	}
}

func keygen(out io.Writer) error {
	key, err := config.NewHostKey()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "CHAT_SSH_HOST_KEY=%s\n", key)
	return err
}

func serve(ctx context.Context, getenv func(string) string, out io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration:\n%w", err)
	}
	slog.SetDefault(ops.NewLogger(out, cfg.LogLevel, cfg.LogFormat))

	health := &ops.Health{}
	ready := func(context.Context) error { return nil }
	opsServer := &http.Server{
		Handler:           ops.NewHandler(ops.NewMetrics(version), health, ready),
		ReadHeaderTimeout: 5 * time.Second,
	}
	opsListener, err := listen(ctx, cfg.OpsPort)
	if err != nil {
		return err
	}
	failed := make(chan error, 1)
	go func() { failed <- opsServer.Serve(opsListener) }()
	slog.Info("started", "version", version, "ops_port", cfg.OpsPort)

	select {
	case err := <-failed:
		return fmt.Errorf("ops server: %w", err)
	case <-ctx.Done():
	}
	health.SetDraining()
	time.Sleep(cfg.ShutdownDrainDelay)
	if err := opsServer.Close(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("ops server: %w", err)
	}
	slog.Info("stopped")
	return nil
}

func listen(ctx context.Context, port int) (net.Listener, error) {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	return l, nil
}
