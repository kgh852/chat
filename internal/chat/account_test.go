package chat_test

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/ops"
	"github.com/kgh852/chat/internal/sshd"
	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/store/storetest"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type fixture struct {
	db    storetest.Database
	store *store.Store
	clock *clock
	*chat.Service
}

func setup(t *testing.T, admins ...string) fixture {
	t.Helper()
	db := storetest.New(t)
	st := db.Open(t)
	c := &clock{now: time.Now()}
	return fixture{db, st, c, chat.New(st, admins, c.Now, ops.NewMetrics("test"))}
}

func person(n int) sshd.Identity {
	return sshd.Identity{
		Fingerprint: fmt.Sprintf("SHA256:%d", n),
		LoginName:   "login",
		Remote:      netip.AddrFrom4([4]byte{10, 0, byte(n >> 8), byte(n)}),
	}
}

func TestNicknameRules(t *testing.T) {
	f := setup(t)
	for i, name := range []string{"mina", "구현", "a_b-1", strings.Repeat("a", 16), "\u1112\u1161\u11abab"} {
		if _, err := f.Register(t.Context(), person(i), name); err != nil {
			t.Errorf("%q refused: %v", name, err)
		}
	}
	for _, name := range []string{"", "a", strings.Repeat("a", 17), "a b", "\u0430dmin", "a\u3164b", "a\x1bb!"} {
		if _, err := f.Register(t.Context(), person(100), name); !errors.Is(err, chat.ErrNicknameInvalid) {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestSuggestNickname(t *testing.T) {
	for login, want := range map[string]string{"mina": "mina", "a": "", "x y": "", "\x1b[2J": ""} {
		if got := chat.SuggestNickname(login); got != want {
			t.Errorf("%q suggests %q", login, got)
		}
	}
}

func TestRegisterRace(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	results := make(chan error, 10)
	for i := range 10 {
		wg.Go(func() {
			_, err := f.Register(t.Context(), person(i), "mina")
			results <- err
		})
	}
	wg.Wait()
	close(results)
	won := 0
	for err := range results {
		if err == nil {
			won++
		} else if !errors.Is(err, store.ErrNicknameTaken) {
			t.Errorf("unexpected: %v", err)
		}
	}
	if won != 1 {
		t.Errorf("%d winners", won)
	}
}

func TestSameKeyRegistersTwice(t *testing.T) {
	f := setup(t)
	first, err := f.Register(t.Context(), person(1), "mina")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.Register(t.Context(), person(1), "other")
	if err != nil || second != first {
		t.Errorf("got %+v, %v", second, err)
	}
}

func TestLogin(t *testing.T) {
	f := setup(t, person(1).Fingerprint)
	if _, err := f.Login(t.Context(), person(1)); !errors.Is(err, chat.ErrNotRegistered) {
		t.Errorf("unknown key: %v", err)
	}
	for i, name := range []string{1: "boss", 2: "mina"} {
		if name == "" {
			continue
		}
		if _, err := f.Register(t.Context(), person(i), name); err != nil {
			t.Fatal(err)
		}
	}
	boss, err := f.Login(t.Context(), person(1))
	if err != nil || !boss.Admin || boss.Nickname != "boss" {
		t.Errorf("admin: %+v, %v", boss, err)
	}
	mina, err := f.Login(t.Context(), person(2))
	if err != nil || mina.Admin || mina.Guest {
		t.Errorf("user: %+v, %v", mina, err)
	}
}

func TestGuest(t *testing.T) {
	f := setup(t)
	guest, err := f.Login(t.Context(), sshd.Identity{LoginName: "x"})
	if err != nil || !guest.Guest || guest.Admin {
		t.Errorf("guest: %+v, %v", guest, err)
	}
	if _, err := f.Register(t.Context(), sshd.Identity{}, "mina"); !errors.Is(err, chat.ErrReadOnly) {
		t.Errorf("guest registered: %v", err)
	}
}

func TestRename(t *testing.T) {
	f := setup(t)
	account, err := f.Register(t.Context(), person(1), "mina")
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := f.Rename(t.Context(), account, "MINA")
	if err != nil || renamed.Nickname != "MINA" || renamed.UserID != account.UserID {
		t.Errorf("got %+v, %v", renamed, err)
	}
	if _, err := f.Rename(t.Context(), account, "a b"); !errors.Is(err, chat.ErrNicknameInvalid) {
		t.Errorf("invalid: %v", err)
	}
	if _, err := f.Rename(t.Context(), chat.Account{Guest: true}, "mina2"); !errors.Is(err, chat.ErrReadOnly) {
		t.Errorf("guest: %v", err)
	}
}

func TestAccountLimit(t *testing.T) {
	f := setup(t)
	at := func(n int) sshd.Identity {
		id := person(n)
		id.Remote = netip.MustParseAddr("192.0.2.1")
		return id
	}
	for i := range 2 {
		if _, err := f.Register(t.Context(), at(i), "taken"); i > 0 && !errors.Is(err, store.ErrNicknameTaken) {
			t.Fatalf("a refused nickname must not use up the limit: %v", err)
		}
		if _, err := f.Register(t.Context(), at(i), fmt.Sprintf("user%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Register(t.Context(), at(9), "user9"); err != nil {
		t.Fatalf("third account: %v", err)
	}
	if _, err := f.Register(t.Context(), at(10), "user10"); !errors.Is(err, chat.ErrTooManyAccounts) {
		t.Errorf("fourth account: %v", err)
	}
	if _, err := f.Login(t.Context(), at(9)); err != nil {
		t.Errorf("login: %v", err)
	}
	f.clock.Advance(time.Hour)
	if _, err := f.Register(t.Context(), at(10), "user10"); err != nil {
		t.Errorf("after an hour: %v", err)
	}
}

func TestRenameOncePerHour(t *testing.T) {
	f := setup(t)
	mina, other := f.join(t, 1, "mina"), f.join(t, 2, "other")
	if _, err := f.Rename(t.Context(), mina, "other"); !errors.Is(err, store.ErrNicknameTaken) {
		t.Fatal(err)
	}
	if _, err := f.Rename(t.Context(), mina, "mina2"); err != nil {
		t.Fatalf("a refused rename must not use up the limit: %v", err)
	}
	if _, err := f.Rename(t.Context(), mina, "mina3"); !errors.Is(err, chat.ErrRenamedRecently) {
		t.Errorf("second rename: %v", err)
	}
	if _, err := f.Rename(t.Context(), other, "other2"); err != nil {
		t.Errorf("someone else: %v", err)
	}
	f.clock.Advance(time.Hour)
	if _, err := f.Rename(t.Context(), mina, "mina3"); err != nil {
		t.Errorf("an hour later: %v", err)
	}
}

func TestOldNicknameStaysWithItsOwner(t *testing.T) {
	f := setup(t)
	mina, other := f.join(t, 1, "mina"), f.join(t, 2, "other")
	if _, err := f.Rename(t.Context(), mina, "mina2"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Rename(t.Context(), other, "MINA"); !errors.Is(err, store.ErrNicknameTaken) {
		t.Errorf("rename to a former name: %v", err)
	}
	if _, err := f.Register(t.Context(), person(3), "mina"); !errors.Is(err, store.ErrNicknameTaken) {
		t.Errorf("register a former name: %v", err)
	}
	f.clock.Advance(time.Hour)
	if back, err := f.Rename(t.Context(), mina, "mina"); err != nil || back.Nickname != "mina" {
		t.Errorf("taking the own name back: %+v, %v", back, err)
	}
}
