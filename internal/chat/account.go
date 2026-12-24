package chat

import (
	"context"
	"errors"
	"regexp"
	"strconv"

	"github.com/kgh852/chat/internal/sshd"
	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/text"
)

const maxNickname = 16

var (
	ErrNotRegistered   = errors.New("not registered")
	ErrBanned          = errors.New("banned")
	ErrNicknameInvalid = errors.New("nickname invalid")
	ErrTooManyAccounts = errors.New("too many new accounts")
	ErrRenamedRecently = errors.New("renamed recently")
)

var nicknamePattern = regexp.MustCompile(`^[A-Za-z0-9_가-힣-]{2,16}$`)

type Account struct {
	UserID   int64
	Nickname string
	Admin    bool
	Guest    bool
}

func SuggestNickname(loginName string) string {
	name, err := parseNickname(loginName)
	if err != nil {
		return ""
	}
	return name
}

func parseNickname(raw string) (string, error) {
	name := text.Clean(raw, maxNickname+1)
	if !nicknamePattern.MatchString(name) {
		return "", ErrNicknameInvalid
	}
	return name, nil
}

func (s *Service) Login(ctx context.Context, id sshd.Identity) (Account, error) {
	if id.Guest() {
		return Account{Guest: true}, nil
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	user, err := s.store.UserByFingerprint(ctx, id.Fingerprint)
	if errors.Is(err, store.ErrNotFound) {
		return Account{}, ErrNotRegistered
	}
	if err != nil {
		return Account{}, s.observe(err)
	}
	return s.account(user)
}

func (s *Service) Register(ctx context.Context, id sshd.Identity, nickname string) (Account, error) {
	if id.Guest() {
		return Account{}, ErrReadOnly
	}
	name, err := parseNickname(nickname)
	if err != nil {
		return Account{}, err
	}
	if account, err := s.Login(ctx, id); !errors.Is(err, ErrNotRegistered) {
		return account, err
	}
	refund, ok := s.newAccounts.take(id.Client())
	if !ok {
		return Account{}, ErrTooManyAccounts
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	user, err := s.store.CreateUser(ctx, id.Fingerprint, name)
	if err != nil {
		refund()
		return Account{}, s.observe(err)
	}
	return s.account(user)
}

func (s *Service) Rename(ctx context.Context, a Account, nickname string) (Account, error) {
	if a.Guest {
		return a, ErrReadOnly
	}
	name, err := parseNickname(nickname)
	if err != nil {
		return a, err
	}
	refund, ok := s.renames.take(strconv.FormatInt(a.UserID, 10))
	if !ok {
		return a, ErrRenamedRecently
	}
	ctx, cancel := limited(ctx)
	defer cancel()
	if err := s.store.RenameUser(ctx, a.UserID, name); err != nil {
		refund()
		return a, s.observe(err)
	}
	a.Nickname = name
	return a, nil
}

func (s *Service) account(user store.User) (Account, error) {
	if user.Banned {
		return Account{}, ErrBanned
	}
	return Account{UserID: user.ID, Nickname: user.Nickname, Admin: s.admins[user.Fingerprint]}, nil
}
