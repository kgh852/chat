package sshd

import (
	"context"
	"errors"
	"log/slog"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	wishtea "charm.land/wish/v2/bubbletea"
)

const (
	unknownColumns = 80
	unknownRows    = 24
)

type Screen func(ctx context.Context, id Identity) tea.Model

type windowFeed chan ssh.Window

func (f windowFeed) replace(w ssh.Window) {
	for {
		select {
		case f <- w:
			return
		default:
		}
		select {
		case <-f:
		default:
		}
	}
}

func (s *Server) preparePty(inner ssh.PtyHandler) ssh.PtyHandler {
	return func(ctx ssh.Context, sess ssh.Session, pty ssh.Pty) (func() error, error) {
		release, err := inner(ctx, sess, pty)
		if err != nil {
			return nil, err
		}
		_, changes, _ := sess.Pty()
		feed := make(windowFeed, 1)
		s.windows.Store(sess, feed)
		go func() {
			for w := range changes {
				feed.replace(s.clamp(w))
			}
		}()
		return func() error {
			s.windows.Delete(sess)
			return release()
		}, nil
	}
}

func (s *Server) clamp(w ssh.Window) ssh.Window {
	return ssh.Window{
		Width:  dimension(w.Width, unknownColumns, s.limits.MaxColumns),
		Height: dimension(w.Height, unknownRows, s.limits.MaxRows),
	}
}

func dimension(value, unknown, limit int) int {
	if value <= 0 {
		return unknown
	}
	return min(value, limit)
}

func (s *Server) runScreen(sess ssh.Session, id Identity) {
	ctx, cancel := context.WithCancel(sess.Context())
	defer cancel()
	pty, _, _ := sess.Pty()
	size := s.clamp(pty.Window)
	options := append(wishtea.MakeOptions(sess),
		tea.WithContext(ctx),
		tea.WithoutSignalHandler(),
		tea.WithInput(nil),
		tea.WithWindowSize(size.Width, size.Height),
	)
	program := tea.NewProgram(s.screen(ctx, id), options...)

	finished := make(chan struct{})
	defer close(finished)
	go s.forwardWindows(sess, program, finished)
	go func() {
		if err := forwardInput(ctx, sess, pty.Term, program.Send); errors.Is(err, errEndlessInput) {
			program.Send(tea.Quit())
		}
	}()
	go func() {
		select {
		case <-s.stopping:
			program.Send(tea.Quit())
		case <-finished:
		}
	}()
	if _, err := program.Run(); err != nil && sess.Context().Err() == nil {
		slog.Error("screen ended", "error", err)
	}
}

func (s *Server) forwardWindows(sess ssh.Session, program *tea.Program, finished <-chan struct{}) {
	value, ok := s.windows.Load(sess)
	if !ok {
		return
	}
	feed := value.(windowFeed)
	for {
		select {
		case <-finished:
			return
		case w := <-feed:
			program.Send(tea.WindowSizeMsg{Width: w.Width, Height: w.Height})
		}
	}
}
