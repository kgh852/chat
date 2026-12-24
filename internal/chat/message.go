package chat

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/text"
)

const (
	MaxMessage     = 500
	historyPage    = 100
	messagesInRow  = 5
	messagesWindow = 5 * time.Second
)

var (
	ErrEmpty   = errors.New("message empty")
	ErrTooFast = errors.New("too many messages")
)

func (s *Service) Send(ctx context.Context, a Account, roomID int64, key, body string) error {
	err := s.send(ctx, a, roomID, key, body)
	switch {
	case err == nil:
		s.metrics.Messages.WithLabelValues("sent").Inc()
	case errors.Is(err, ErrTooFast):
		s.metrics.Messages.WithLabelValues("limited").Inc()
	default:
		s.metrics.Messages.WithLabelValues("rejected").Inc()
	}
	return err
}

func (s *Service) send(ctx context.Context, a Account, roomID int64, key, body string) error {
	if a.Guest {
		return ErrReadOnly
	}
	body = strings.TrimSpace(text.Clean(body, MaxMessage))
	if text.Blank(body) {
		return ErrEmpty
	}
	refund, ok := s.sending.take(strconv.FormatInt(a.UserID, 10))
	if !ok {
		return ErrTooFast
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	_, err := s.store.InsertMessage(ctx, roomID, a.UserID, key, body)
	if errors.Is(err, store.ErrNotFound) {
		return ErrBanned
	}
	if errors.Is(err, store.ErrAlreadySent) {
		return nil
	}
	if err != nil {
		refund()
	}
	return s.observe(err)
}

func (s *Service) History(ctx context.Context, roomID, beforeID int64) ([]store.Message, error) {
	ctx, cancel := limited(ctx)
	defer cancel()
	page, err := s.store.MessagesBefore(ctx, roomID, beforeID, historyPage)
	return page, s.observe(err)
}

func (s *Service) Rooms(ctx context.Context) ([]store.Room, error) {
	ctx, cancel := limited(ctx)
	defer cancel()
	rooms, err := s.store.Rooms(ctx)
	return rooms, s.observe(err)
}
