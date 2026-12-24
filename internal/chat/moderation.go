package chat

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/kgh852/chat/internal/store"
)

const (
	maxDeleted   = 50
	sweepTimeout = 5 * time.Minute
)

var (
	ErrNotAdmin = errors.New("not an admin")
	ErrAdminBan = errors.New("admins cannot be banned")
	ErrRoomName = errors.New("room name invalid")
)

var roomNamePattern = regexp.MustCompile(`^[a-z0-9-]{2,20}$`)

func (s *Service) CreateRoom(ctx context.Context, a Account, name string) error {
	if !a.Admin {
		return ErrNotAdmin
	}
	if !roomNamePattern.MatchString(name) {
		return ErrRoomName
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	return s.observe(s.store.CreateRoom(ctx, name, a.UserID))
}

func (s *Service) DeleteLast(ctx context.Context, a Account, roomID int64, nickname string, count int) error {
	return s.moderate(ctx, a, nickname, func(ctx context.Context, user store.User) error {
		_, err := s.store.DeleteLast(ctx, roomID, user.ID, min(max(count, 1), maxDeleted))
		return err
	})
}

func (s *Service) Ban(ctx context.Context, a Account, nickname string) error {
	return s.moderate(ctx, a, nickname, func(ctx context.Context, user store.User) error {
		if s.admins[user.Fingerprint] {
			return ErrAdminBan
		}
		return s.store.SetBanned(ctx, user.ID, true)
	})
}

func (s *Service) Unban(ctx context.Context, a Account, nickname string) error {
	return s.moderate(ctx, a, nickname, func(ctx context.Context, user store.User) error {
		return s.store.SetBanned(ctx, user.ID, false)
	})
}

func (s *Service) moderate(ctx context.Context, a Account, nickname string, act func(context.Context, store.User) error) error {
	if !a.Admin {
		return ErrNotAdmin
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	user, err := s.store.UserByNickname(ctx, nickname)
	if err != nil {
		return s.observe(err)
	}
	err = act(ctx, user)
	if errors.Is(err, ErrAdminBan) {
		return err
	}
	return s.observe(err)
}

func (s *Service) Sweep(ctx context.Context, retention time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, sweepTimeout)
	defer cancel()
	return s.observe(s.store.Sweep(ctx, retention))
}

func (s *Service) Beat(ctx context.Context, a Account, sessionID string, roomID int64) error {
	if a.Guest {
		return ErrReadOnly
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	return s.observe(s.store.Beat(ctx, sessionID, a.UserID, roomID))
}

func (s *Service) Leave(ctx context.Context, sessionID string) error {
	ctx, cancel := limited(ctx)
	defer cancel()
	return s.observe(s.store.Leave(ctx, sessionID))
}

func (s *Service) Online(ctx context.Context, roomID int64) ([]string, error) {
	ctx, cancel := limited(ctx)
	defer cancel()
	names, err := s.store.Online(ctx, roomID)
	return names, s.observe(err)
}
