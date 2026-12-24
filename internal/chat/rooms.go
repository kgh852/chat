package chat

import (
	"context"
	"crypto/rand"
	"errors"
	"strconv"
	"strings"

	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/text"
)

const (
	MaxRoomName  = 20
	codeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	codeLength   = 10
)

var (
	ErrRoomName     = errors.New("room name invalid")
	ErrTooManyTries = errors.New("too many wrong codes")
	ErrMakingFast   = errors.New("too many new rooms")
)

func newCode() string {
	raw := make([]byte, codeLength)
	_, _ = rand.Read(raw)
	for i, b := range raw {
		raw[i] = codeAlphabet[int(b)%len(codeAlphabet)]
	}
	return string(raw)
}

func showCode(code string) string {
	return code[:4] + "-" + code[4:8] + "-" + code[8:]
}

func parseCode(typed string) (string, error) {
	code := strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToUpper(text.Clean(typed, 2*codeLength)))
	if len(code) != codeLength || strings.Trim(code, codeAlphabet) != "" {
		return "", store.ErrBadCode
	}
	return code, nil
}

func (s *Service) Rooms(ctx context.Context, a Account) ([]store.Room, error) {
	ctx, cancel := limited(ctx)
	defer cancel()
	rooms, err := s.store.Rooms(ctx, a.UserID)
	return rooms, s.observe(err)
}

func (s *Service) CreateRoom(ctx context.Context, a Account, name string) (id int64, code string, err error) {
	if a.Guest {
		return 0, "", ErrReadOnly
	}
	name = strings.TrimSpace(text.Clean(name, MaxRoomName+1))
	if text.Blank(name) || len([]rune(name)) > MaxRoomName {
		return 0, "", ErrRoomName
	}
	refund, ok := s.making.take(a.key())
	if !ok {
		return 0, "", ErrMakingFast
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	code = newCode()
	id, err = s.store.CreateRoom(ctx, a.UserID, name, code)
	if err != nil {
		refund()
		return 0, "", s.observe(err)
	}
	return id, showCode(code), nil
}

func (s *Service) JoinRoom(ctx context.Context, a Account, typed string) (int64, error) {
	if a.Guest {
		return 0, ErrReadOnly
	}
	code, err := parseCode(typed)
	if err != nil {
		return 0, err
	}
	refund, ok := s.codes.take(a.key())
	if !ok {
		return 0, ErrTooManyTries
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	id, err := s.store.JoinRoom(ctx, a.UserID, code)
	if !errors.Is(err, store.ErrBadCode) {
		refund()
	}
	return id, s.observe(err)
}

func (s *Service) OpenDirect(ctx context.Context, a Account, nickname string) (int64, error) {
	if a.Guest {
		return 0, ErrReadOnly
	}
	refund, ok := s.making.take(a.key())
	if !ok {
		return 0, ErrMakingFast
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	other, err := s.store.UserByNickname(ctx, nickname)
	if err != nil {
		refund()
		return 0, s.observe(err)
	}
	id, err := s.store.OpenDirect(ctx, a.UserID, other.ID)
	if err != nil {
		refund()
	}
	return id, s.observe(err)
}

func (s *Service) InviteCode(ctx context.Context, a Account, roomID int64) (string, error) {
	limitedCtx, cancel := limited(ctx)
	defer cancel()
	code, err := s.store.InviteCode(limitedCtx, a.UserID, roomID)
	if err != nil {
		return "", s.observe(err)
	}
	if code == "" {
		return s.RenewCode(ctx, a, roomID)
	}
	return showCode(code), nil
}

func (s *Service) RenewCode(ctx context.Context, a Account, roomID int64) (string, error) {
	ctx, cancel := limited(ctx)
	defer cancel()
	code := newCode()
	if err := s.store.RenewCode(ctx, a.UserID, roomID, code); err != nil {
		return "", s.observe(err)
	}
	return showCode(code), nil
}

func (s *Service) Kick(ctx context.Context, a Account, roomID int64, nickname string) (string, error) {
	ctx, cancel := limited(ctx)
	defer cancel()
	user, err := s.store.UserByNickname(ctx, nickname)
	if err != nil {
		return "", s.observe(err)
	}
	code := newCode()
	if err := s.store.Kick(ctx, a.UserID, roomID, user.ID, code); err != nil {
		return "", s.observe(err)
	}
	return showCode(code), nil
}

func (s *Service) LeaveRoom(ctx context.Context, a Account, roomID int64) error {
	ctx, cancel := limited(ctx)
	defer cancel()
	return s.observe(s.store.LeaveRoom(ctx, a.UserID, roomID))
}

func (s *Service) CloseRoom(ctx context.Context, a Account, roomID int64) error {
	ctx, cancel := limited(ctx)
	defer cancel()
	return s.observe(s.store.CloseRoom(ctx, a.UserID, roomID))
}

func (s *Service) MarkRead(ctx context.Context, a Account, roomID, messageID int64) error {
	ctx, cancel := limited(ctx)
	defer cancel()
	return s.observe(s.store.MarkRead(ctx, a.UserID, roomID, messageID))
}

func (s *Service) People(ctx context.Context, a Account, roomID int64) ([]store.Person, error) {
	ctx, cancel := limited(ctx)
	defer cancel()
	people, err := s.store.People(ctx, a.UserID, roomID)
	return people, s.observe(err)
}

func (a Account) key() string {
	return strconv.FormatInt(a.UserID, 10)
}
