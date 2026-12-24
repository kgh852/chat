package hub_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/ops"
	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/store/storetest"
)

const wait = 5 * time.Second

type world struct {
	db   storetest.Database
	st   *store.Store
	room int64
	user int64
}

func setup(t *testing.T) world {
	t.Helper()
	db := storetest.New(t)
	st := db.Open(t)
	user, err := st.CreateUser(t.Context(), "a", "mina")
	if err != nil {
		t.Fatal(err)
	}
	db.Lobby(t)
	db.Join(t, storetest.LobbyID, user.ID)
	return world{db, st, storetest.LobbyID, user.ID}
}

func (w world) hub(t *testing.T) *hub.Hub {
	t.Helper()
	h := hub.New(w.st, w.db.URL, ops.NewMetrics("test"))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = h.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-h.Ready():
	case <-time.After(wait):
		t.Fatal("hub never listened")
	}
	return h
}

func (w world) say(t *testing.T, body string) store.Message {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		m, err := w.st.InsertMessage(t.Context(), w.room, w.user, "", body)
		if err == nil {
			return m
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func next(t *testing.T, sub *hub.Subscription) hub.Event {
	t.Helper()
	select {
	case e := <-sub.Events():
		return e
	case <-time.After(wait):
		t.Fatal("no event")
		return hub.Event{}
	}
}

func nothing(t *testing.T, sub *hub.Subscription) {
	t.Helper()
	select {
	case e := <-sub.Events():
		t.Errorf("unexpected %+v", e)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestTwoHubsSeeTheMessage(t *testing.T) {
	w := setup(t)
	first, second := w.hub(t).Subscribe(w.user, w.room), w.hub(t).Subscribe(w.user, w.room)
	started := time.Now()
	sent := w.say(t, "안녕")
	for _, sub := range []*hub.Subscription{first, second} {
		e := next(t, sub)
		if e.Kind != hub.MessagePosted || e.Message.ID != sent.ID || e.Message.Body != "안녕" || e.Message.Nickname != "mina" {
			t.Errorf("event = %+v", e)
		}
	}
	if took := time.Since(started); took > time.Second {
		t.Errorf("took %v", took)
	}
	nothing(t, first)
	nothing(t, second)
}

func TestOtherRoomOnlyLearnsThatSomethingWasSaid(t *testing.T) {
	w := setup(t)
	sub := w.hub(t).Subscribe(w.user, w.room+1)
	w.say(t, "secret")
	e := next(t, sub)
	if e.Kind != hub.MessagePosted || e.RoomID != w.room || e.UserID != w.user || e.Message.ID != 0 || e.Message.Body != "" {
		t.Errorf("event = %+v", e)
	}
}

func TestClosedSubscriptionGetsNothing(t *testing.T) {
	w := setup(t)
	sub := w.hub(t).Subscribe(w.user, w.room)
	sub.Close()
	sub.Close()
	w.say(t, "hi")
	nothing(t, sub)
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	w := setup(t)
	h := w.hub(t)
	slow, fast := h.Subscribe(w.user, w.room), h.Subscribe(w.user, w.room)
	go func() {
		for i := range 1000 {
			_, _ = w.st.InsertMessage(context.Background(), w.room, w.user, "", fmt.Sprint(i))
		}
	}()
	for i := range 1000 {
		if e := next(t, fast); e.Message.Body != fmt.Sprint(i) {
			t.Fatalf("got %q, want %d", e.Message.Body, i)
		}
	}
	if !slow.Behind() {
		t.Error("slow subscriber not marked")
	}
	if slow.Behind() {
		t.Error("mark not cleared")
	}
	if fast.Behind() {
		t.Error("fast subscriber marked")
	}
}

type view struct {
	w   world
	sub *hub.Subscription
	ids []int64
}

func (v *view) reload(t *testing.T) {
	t.Helper()
	page, err := v.w.st.MessagesBefore(t.Context(), v.w.user, v.w.room, 0, 100)
	if err != nil {
		return
	}
	for _, m := range page {
		v.add(m.ID)
	}
}

func (v *view) add(id int64) {
	if !slices.Contains(v.ids, id) {
		v.ids = append(v.ids, id)
	}
}

func (v *view) waitFor(t *testing.T, want ...int64) {
	t.Helper()
	deadline := time.After(2 * wait)
	for {
		if v.sub.Behind() {
			v.reload(t)
		}
		missing := slices.ContainsFunc(want, func(id int64) bool { return !slices.Contains(v.ids, id) })
		if !missing {
			return
		}
		select {
		case e := <-v.sub.Events():
			if e.Kind == hub.MessagePosted {
				v.add(e.Message.ID)
			}
		case <-deadline:
			t.Fatalf("saw %v, want %v", v.ids, want)
		}
	}
}

func TestReconnectLosesNothing(t *testing.T) {
	w := setup(t)
	v := &view{w: w, sub: w.hub(t).Subscribe(w.user, w.room)}
	w.db.DropConnections(t)
	var want []int64
	for i := range 5 {
		want = append(want, w.say(t, fmt.Sprint(i)).ID)
	}
	v.waitFor(t, want...)
	v.waitFor(t, w.say(t, "after").ID)
}

func TestLateCommitIsDelivered(t *testing.T) {
	w := setup(t)
	v := &view{w: w, sub: w.hub(t).Subscribe(w.user, w.room)}
	conn, err := pgx.Connect(t.Context(), w.db.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	late, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var lateID int64
	if err := late.QueryRow(t.Context(),
		"INSERT INTO messages (room_id, user_id, body) VALUES ($1, $2, 'late') RETURNING id", w.room, w.user).Scan(&lateID); err != nil {
		t.Fatal(err)
	}
	if _, err := late.Exec(t.Context(), "SELECT pg_notify('chat', json_build_object('kind', 'message', 'room', $1::bigint, 'id', $2::bigint)::text)", w.room, lateID); err != nil {
		t.Fatal(err)
	}
	early := w.say(t, "early")
	if early.ID <= lateID {
		t.Fatal("setup: IDs not reversed")
	}
	v.waitFor(t, early.ID)
	if err := late.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	v.waitFor(t, lateID)
}

func TestModerationReachesEverySession(t *testing.T) {
	w := setup(t)
	here, elsewhere := w.hub(t).Subscribe(w.user, w.room), w.hub(t).Subscribe(w.user, w.room+1)
	if _, err := w.st.DeleteLast(t.Context(), w.room, w.user, 1); err != nil {
		t.Fatal(err)
	}
	if e := next(t, here); e.Kind != hub.MessagesGone {
		t.Errorf("event = %+v", e)
	}
	if err := w.st.SetBanned(t.Context(), w.user, true); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []*hub.Subscription{here, elsewhere} {
		if e := next(t, sub); e.Kind != hub.UserBanned || e.UserID != w.user {
			t.Errorf("event = %+v", e)
		}
	}
}

func TestStrangersLearnNothing(t *testing.T) {
	w := setup(t)
	stranger, err := w.st.CreateUser(t.Context(), "b", "stranger")
	if err != nil {
		t.Fatal(err)
	}
	h := w.hub(t)
	elsewhere, sameRoom := h.Subscribe(stranger.ID, 0), h.Subscribe(stranger.ID, w.room)
	w.say(t, "secret")
	nothing(t, elsewhere)
	nothing(t, sameRoom)
}

func TestRemovedMemberStopsReceiving(t *testing.T) {
	w := setup(t)
	jun, err := w.st.CreateUser(t.Context(), "b", "jun")
	if err != nil {
		t.Fatal(err)
	}
	w.db.Join(t, w.room, jun.ID)
	h := w.hub(t)
	left, stays := h.Subscribe(jun.ID, w.room), h.Subscribe(w.user, w.room)
	if err := w.st.LeaveRoom(t.Context(), jun.ID, w.room); err != nil {
		t.Fatal(err)
	}
	if e := next(t, left); e.Kind != hub.RoomsChanged {
		t.Errorf("event = %+v", e)
	}
	w.say(t, "after")
	if e := next(t, stays); e.Kind != hub.MessagePosted || e.Message.Body != "after" {
		t.Errorf("event = %+v", e)
	}
	nothing(t, left)
}
