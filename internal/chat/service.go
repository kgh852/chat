package chat

import (
	"context"
	"errors"
	"time"

	"github.com/kgh852/chat/internal/ops"
	"github.com/kgh852/chat/internal/store"
)

const (
	queryTimeout       = 2500 * time.Millisecond
	accountsPerAddress = 3
	accountWindow      = time.Hour
	renamesPerUser     = 1
	renameWindow       = time.Hour
	codeTries          = 10
	codeWindow         = 10 * time.Minute
	roomsMade          = 20
	roomWindow         = time.Hour
)

var ErrReadOnly = errors.New("guests can only read")

type Service struct {
	store       *store.Store
	admins      map[string]bool
	metrics     *ops.Metrics
	newAccounts *rateLimit
	sending     *rateLimit
	renames     *rateLimit
	codes       *rateLimit
	making      *rateLimit
}

func New(st *store.Store, admins []string, now func() time.Time, m *ops.Metrics) *Service {
	s := &Service{
		store:       st,
		admins:      map[string]bool{},
		metrics:     m,
		newAccounts: newRateLimit(accountsPerAddress, accountWindow, now),
		sending:     newRateLimit(messagesInRow, messagesWindow, now),
		renames:     newRateLimit(renamesPerUser, renameWindow, now),
		codes:       newRateLimit(codeTries, codeWindow, now),
		making:      newRateLimit(roomsMade, roomWindow, now),
	}
	for _, fingerprint := range admins {
		s.admins[fingerprint] = true
	}
	return s
}

func limited(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, queryTimeout)
}

func (s *Service) observe(err error) error {
	for _, expected := range []error{
		nil, context.Canceled, store.ErrNotFound, store.ErrNicknameTaken, store.ErrNotMember, store.ErrNotOwner, store.ErrAlone,
		store.ErrBadCode, store.ErrRoomFull, store.ErrTooManyRooms, store.ErrTooManyDirects,
	} {
		if errors.Is(err, expected) {
			return err
		}
	}
	s.metrics.DependencyErrors.WithLabelValues("postgres").Inc()
	return err
}
