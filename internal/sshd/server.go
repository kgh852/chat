package sshd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"charm.land/ssh"
	gossh "golang.org/x/crypto/ssh"

	"github.com/kgh852/chat/internal/ops"
)

const closeGrace = time.Second

type Server struct {
	ssh      *ssh.Server
	limits   Limits
	limiter  *limiter
	screen   Screen
	metrics  *ops.Metrics
	windows  sync.Map
	stopping chan struct{}
	stopOnce sync.Once
	notice   string
}

func New(hostKeyPEM []byte, limits Limits, screen Screen, m *ops.Metrics) (*Server, error) {
	s := &Server{
		limits:   limits,
		limiter:  newLimiter(limits),
		screen:   screen,
		metrics:  m,
		stopping: make(chan struct{}),
	}
	s.ssh = &ssh.Server{
		Version:                    "chat",
		HandshakeTimeout:           limits.HandshakeTimeout,
		PublicKeyHandler:           acceptAnyKey,
		KeyboardInteractiveHandler: acceptGuest,
		Handler:                    s.handle,
		ConnCallback:               s.admit,
		SessionRequestCallback:     terminalOnly,
		ChannelHandlers:            map[string]ssh.ChannelHandler{"session": s.openChannel},
		RequestHandlers:            map[string]ssh.RequestHandler{},
		SubsystemHandlers:          map[string]ssh.SubsystemHandler{},
		ConnectionFailedCallback: func(net.Conn, error) {
			m.Connections.WithLabelValues("failed").Inc()
		},
	}
	for _, option := range []ssh.Option{ssh.HostKeyPEM(hostKeyPEM), ssh.EmulatePty()} {
		if err := s.ssh.SetOption(option); err != nil {
			return nil, fmt.Errorf("ssh server: %w", err)
		}
	}
	s.ssh.PtyHandler = s.preparePty(s.ssh.PtyHandler)
	return s, nil
}

func (s *Server) Serve(l net.Listener) error {
	if err := s.ssh.Serve(l); !errors.Is(err, ssh.ErrServerClosed) {
		return fmt.Errorf("ssh server: %w", err)
	}
	return nil
}

func (s *Server) Stop(ctx context.Context, notice string) error {
	s.stopOnce.Do(func() {
		s.notice = notice
		close(s.stopping)
	})
	defer func() { _ = s.ssh.Close() }()
	if err := s.waitForSessions(ctx); err != nil {
		return err
	}
	grace, cancel := context.WithTimeout(ctx, closeGrace)
	defer cancel()
	if err := s.ssh.Shutdown(grace); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("ssh server: %w", err)
	}
	return nil
}

func (s *Server) waitForSessions(ctx context.Context) error {
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for s.limiter.openSessions() > 0 {
		select {
		case <-ctx.Done():
			return fmt.Errorf("sessions still open: %w", ctx.Err())
		case <-poll.C:
		}
	}
	return nil
}

func (s *Server) admit(ctx ssh.Context, conn net.Conn) net.Conn {
	release, ok := s.limiter.connect(address(conn.RemoteAddr()))
	if !ok {
		s.metrics.Connections.WithLabelValues("limited").Inc()
		return nil
	}
	tracked := track(conn, release, s.limits.HandshakeTimeout, s.limits.UnusedTimeout)
	ctx.SetValue(connectionKey{}, tracked)
	return tracked
}

func (s *Server) openChannel(srv *ssh.Server, conn *gossh.ServerConn, channel gossh.NewChannel, ctx ssh.Context) {
	select {
	case <-s.stopping:
		_ = channel.Reject(gossh.ResourceShortage, "server is restarting")
		return
	default:
	}
	tracked := ctx.Value(connectionKey{}).(*connection)
	release, ok := s.limiter.openSession(address(conn.RemoteAddr()))
	if !ok {
		s.metrics.Connections.WithLabelValues("limited").Inc()
		if tracked.refuse() {
			_ = tracked.Close()
			return
		}
		_ = channel.Reject(gossh.ResourceShortage, "too many open sessions")
		return
	}
	defer release()
	tracked.sessionOpened()
	defer tracked.sessionClosed()
	life, cancel := newSessionContext(ctx)
	defer life.waitForScreen()
	defer cancel()
	go keepAlive(life, conn, s.limits.KeepaliveEvery, s.limits.KeepaliveReply)
	go s.dropWithoutScreen(life, tracked)
	ssh.DefaultSessionHandler(srv, conn, filteredChannel{channel, func() { _ = tracked.Close() }}, life)
}

func (s *Server) dropWithoutScreen(life *sessionContext, conn *connection) {
	timeout := time.NewTimer(s.limits.UnusedTimeout)
	defer timeout.Stop()
	select {
	case <-life.started:
	case <-life.Done():
	case <-timeout.C:
		_ = conn.Close()
	}
}

func terminalOnly(sess ssh.Session, requestType string) bool {
	_, _, hasPty := sess.Pty()
	if requestType != "shell" || !hasPty || sess.RawCommand() != "" {
		return false
	}
	sess.Context().(*sessionContext).screenStarted()
	return true
}

func (s *Server) handle(sess ssh.Session) {
	defer sess.Context().(*sessionContext).screenEnded()
	id := identify(sess)
	kind := "user"
	if id.Guest() {
		kind = "guest"
	}
	s.metrics.Connections.WithLabelValues("accepted").Inc()
	open := s.metrics.Sessions.WithLabelValues(kind)
	open.Inc()
	defer open.Dec()
	started := time.Now()
	defer func() { s.metrics.SessionDuration.Observe(time.Since(started).Seconds()) }()

	s.runScreen(sess, id)

	select {
	case <-s.stopping:
		_, _ = io.WriteString(sess, s.notice+"\r\n")
	default:
	}
}
