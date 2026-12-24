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

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/config"
	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/ops"
	"github.com/kgh852/chat/internal/sshd"
	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/ui"
)

const (
	databaseWait  = 30 * time.Second
	stopTimeout   = 10 * time.Second
	restartNotice = "Server is restarting. Run the same command to come back."
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, sshd.DefaultLimits())
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer, limits sshd.Limits) error {
	switch {
	case len(args) == 0 || args[0] == "serve":
		return serve(ctx, getenv, out, limits)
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

func serve(ctx context.Context, getenv func(string) string, out io.Writer, limits sshd.Limits) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration:\n%w", err)
	}
	slog.SetDefault(ops.NewLogger(out, cfg.LogLevel, cfg.LogFormat))

	metrics := ops.NewMetrics(version)
	health := &ops.Health{}
	st, err := openStore(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	events := hub.New(st, cfg.DatabaseURL, metrics)
	hubCtx, stopHub := context.WithCancel(context.WithoutCancel(ctx))
	defer stopHub()
	go func() { _ = events.Run(hubCtx) }()
	service := chat.New(st, cfg.AdminFingerprints, time.Now, metrics)
	go sweepHourly(hubCtx, service, cfg.MessageRetention)
	screen := func(ctx context.Context, id sshd.Identity) tea.Model {
		return ui.New(ctx, service, func(userID, roomID int64) ui.Feed { return events.Subscribe(userID, roomID) }, id)
	}
	sshServer, err := sshd.New(cfg.HostKeyPEM, limits, screen, metrics)
	if err != nil {
		return err
	}
	opsServer := &http.Server{
		Handler:           ops.NewHandler(metrics, health, st.Ping),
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

func sweepHourly(ctx context.Context, service *chat.Service, retention time.Duration) {
	for {
		if err := service.Sweep(ctx, retention); err != nil && ctx.Err() == nil {
			slog.Error("sweep failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

func openStore(ctx context.Context, databaseURL string) (*store.Store, error) {
	st, err := store.Open(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, databaseWait)
	defer cancel()
	for {
		err := st.Migrate(ctx)
		if err == nil {
			return st, nil
		}
		slog.Warn("database not ready", "error", err)
		select {
		case <-ctx.Done():
			st.Close()
			return nil, fmt.Errorf("database not ready within %s: %w", databaseWait, err)
		case <-time.After(time.Second):
		}
	}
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
