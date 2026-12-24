package hub

import (
	"sync"
	"sync/atomic"

	"github.com/kgh852/chat/internal/store"
)

type Kind string

const (
	MessagePosted Kind = "message"
	MessagesGone  Kind = "gone"
	RoomsChanged  Kind = "rooms"
	UserBanned    Kind = "banned"
	Missed        Kind = "missed"
)

type Event struct {
	Kind    Kind
	RoomID  int64
	UserID  int64
	Message store.Message
}

const bufferSize = 64

type Subscription struct {
	userID int64
	roomID int64
	events chan Event
	behind atomic.Bool
	leave  func()
}

func newSubscription(userID, roomID int64, leave func(*Subscription)) *Subscription {
	s := &Subscription{userID: userID, roomID: roomID, events: make(chan Event, bufferSize)}
	s.leave = sync.OnceFunc(func() { leave(s) })
	return s
}

func (s *Subscription) Events() <-chan Event {
	return s.events
}

func (s *Subscription) Behind() bool {
	return s.behind.Swap(false)
}

func (s *Subscription) Close() {
	s.leave()
}

func (s *Subscription) offer(e Event) (dropped bool) {
	if e.Kind == Missed {
		s.behind.Store(true)
	}
	select {
	case s.events <- e:
		return false
	default:
		return !s.behind.Swap(true)
	}
}
