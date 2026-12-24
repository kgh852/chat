package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kgh852/chat/internal/ops"
	"github.com/kgh852/chat/internal/store"
)

const (
	firstRetry     = 100 * time.Millisecond
	lastRetry      = 5 * time.Second
	connectTimeout = 5 * time.Second
	quietCheck     = 10 * time.Second
	queryTimeout   = 3 * time.Second
)

type Hub struct {
	store       *store.Store
	databaseURL string
	metrics     *ops.Metrics
	ready       chan struct{}
	readyOnce   sync.Once

	mu            sync.Mutex
	subscriptions map[*Subscription]struct{}
}

func New(st *store.Store, databaseURL string, m *ops.Metrics) *Hub {
	return &Hub{
		store:         st,
		databaseURL:   databaseURL,
		metrics:       m,
		ready:         make(chan struct{}),
		subscriptions: map[*Subscription]struct{}{},
	}
}

func (h *Hub) Ready() <-chan struct{} {
	return h.ready
}

func (h *Hub) Subscribe(userID, roomID int64) *Subscription {
	s := newSubscription(userID, roomID, h.remove)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subscriptions[s] = struct{}{}
	return s
}

func (h *Hub) remove(s *Subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subscriptions, s)
}

func (h *Hub) Run(ctx context.Context) error {
	retry := firstRetry
	for {
		listened, err := h.listen(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if listened {
			retry = firstRetry
		}
		h.metrics.DependencyErrors.WithLabelValues("postgres").Inc()
		slog.Warn("event connection lost", "error", err, "retry_in", retry)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retry):
		}
		retry = min(2*retry, lastRetry)
	}
}

func (h *Hub) listen(ctx context.Context) (listened bool, err error) {
	conn, err := h.connect(ctx)
	if err != nil {
		return false, err
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = conn.Close(closing)
	}()
	h.broadcast(Event{Kind: Missed})
	h.readyOnce.Do(func() { close(h.ready) })
	for {
		n, err := waitForNotice(ctx, conn)
		if err != nil {
			return true, err
		}
		if n != nil {
			h.dispatch(ctx, n.Payload)
		}
	}
}

func (h *Hub) connect(ctx context.Context) (*pgx.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(h.databaseURL)
	if err != nil {
		return nil, errors.New("invalid database URL")
	}
	conn, err := pgx.ConnectConfig(ctx, cfg.ConnConfig)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if _, err := conn.Exec(ctx, "LISTEN "+store.Channel); err != nil {
		_ = conn.Close(ctx)
		return nil, fmt.Errorf("listen: %w", err)
	}
	return conn, nil
}

func waitForNotice(ctx context.Context, conn *pgx.Conn) (*pgconn.Notification, error) {
	quiet, cancel := context.WithTimeout(ctx, quietCheck)
	defer cancel()
	n, err := conn.WaitForNotification(quiet)
	if err == nil {
		return n, nil
	}
	if ctx.Err() != nil || !pgconn.Timeout(err) {
		return nil, fmt.Errorf("wait: %w", err)
	}
	checking, cancelCheck := context.WithTimeout(ctx, queryTimeout)
	defer cancelCheck()
	if err := conn.Ping(checking); err != nil {
		return nil, fmt.Errorf("check: %w", err)
	}
	return nil, nil
}

func (h *Hub) dispatch(ctx context.Context, payload string) {
	var n store.Notice
	if err := json.Unmarshal([]byte(payload), &n); err != nil {
		slog.Error("unreadable notice", "error", err)
		return
	}
	if !n.Sent.IsZero() {
		h.metrics.Delivery.Observe(max(time.Since(n.Sent), 0).Seconds())
	}
	switch n.Kind {
	case store.NoticeMessage:
		h.deliverMessage(ctx, n)
	case store.NoticeGone:
		h.send(inRoom(n.Room), Event{Kind: MessagesGone, RoomID: n.Room})
	case store.NoticeRooms:
		h.send(func(s *Subscription) bool { return s.userID == n.User }, Event{Kind: RoomsChanged})
	case store.NoticeBanned:
		h.broadcast(Event{Kind: UserBanned, UserID: n.User})
	}
}

func (h *Hub) deliverMessage(ctx context.Context, n store.Notice) {
	if !h.any(everyone) {
		return
	}
	reading, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	members, err := h.store.Members(reading, n.Room)
	if err != nil {
		h.miss()
		return
	}
	member := func(s *Subscription) bool { return slices.Contains(members, s.userID) }
	here := func(s *Subscription) bool { return s.roomID == n.Room && member(s) }
	h.send(func(s *Subscription) bool { return s.roomID != n.Room && member(s) },
		Event{Kind: MessagePosted, RoomID: n.Room, UserID: n.User})
	if !h.any(here) {
		return
	}
	m, err := h.store.Message(reading, n.ID)
	if errors.Is(err, store.ErrNotFound) {
		return
	}
	if err != nil {
		h.miss()
		return
	}
	h.send(here, Event{Kind: MessagePosted, RoomID: n.Room, UserID: n.User, Message: m})
}

func (h *Hub) miss() {
	h.metrics.DependencyErrors.WithLabelValues("postgres").Inc()
	h.broadcast(Event{Kind: Missed})
}

func everyone(*Subscription) bool {
	return true
}

func inRoom(roomID int64) func(*Subscription) bool {
	return func(s *Subscription) bool { return s.roomID == roomID }
}

func (h *Hub) any(match func(*Subscription) bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subscriptions {
		if match(s) {
			return true
		}
	}
	return false
}

func (h *Hub) broadcast(e Event) {
	h.send(everyone, e)
}

func (h *Hub) send(match func(*Subscription) bool, e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subscriptions {
		if match(s) && s.offer(e) {
			h.metrics.SessionsBehind.Inc()
		}
	}
}
