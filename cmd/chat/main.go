package main

import (
	"context"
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
	"github.com/kgh852/chat/internal/sshd"
)

const (
	stopTimeout   = 10 * time.Second
	restartNotice = "Server is restarting. Run the same command to come back."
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

	metrics := ops.NewMetrics(version)
	health := &ops.Health{}
	ready := func(context.Context) error { return nil }
	sshServer, err := sshd.New(cfg.HostKeyPEM, sshd.DefaultLimits(), newWelcome, metrics)
	if err != nil {
		return err
	}
	opsServer := &http.Server{
		Handler:           ops.NewHandler(metrics, health, ready),
		ReadHeaderTimeout: 5 * time.Second,
	}
	defer func() { _ = opsServer.Close() }()

	failed := make(chan error, 2)
	if err := start(ctx, cfg.OpsPort, opsServer.Serve, failed); err != nil {
		return err
	}
	if err := start(ctx, cfg.SSHPort, sshServer.Serve, failed); err != nil {
		return err
	}
	slog.Info("started", "version", version, "ssh_port", cfg.SSHPort, "ops_port", cfg.OpsPort)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	health.SetDraining()
	time.Sleep(cfg.ShutdownDrainDelay)
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	if err := sshServer.Stop(stopCtx, restartNotice); err != nil {
		slog.Warn("sessions cut off", "error", err)
	}
	slog.Info("stopped")
	return nil
}

func start(ctx context.Context, port int, serve func(net.Listener) error, failed chan<- error) error {
	l, err := listen(ctx, port)
	if err != nil {
		return err
	}
	go func() {
		if err := serve(l); err != nil {
			failed <- err
		}
	}()
	return nil
}

func listen(ctx context.Context, port int) (net.Listener, error) {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	return l, nil
}
