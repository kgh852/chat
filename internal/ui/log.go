package ui

import (
	"cmp"
	"slices"

	"github.com/kgh852/chat/internal/store"
)

const maxHeld = 500

type entry struct {
	message store.Message
	lines   []string
}

type messageLog struct {
	entries  []entry
	width    int
	height   int
	offset   int
	unseen   int
	complete bool
}

func byID(e entry, id int64) int {
	return cmp.Compare(e.message.ID, id)
}

func (l *messageLog) resize(width, height int) {
	if width != l.width {
		l.width = width
		for i := range l.entries {
			l.entries[i].lines = messageLines(l.entries[i].message, width)
		}
	}
	l.height = height
	l.clamp()
}

func (l *messageLog) add(m store.Message) {
	at, exists := slices.BinarySearchFunc(l.entries, m.ID, byID)
	if exists {
		return
	}
	e := entry{message: m, lines: messageLines(m, l.width)}
	l.entries = slices.Insert(l.entries, at, e)
	if l.offset > 0 {
		l.offset += len(e.lines)
		l.unseen++
	}
	l.trim()
}

func (l *messageLog) replace(messages []store.Message) {
	l.entries, l.complete = nil, false
	offset, unseen := l.offset, l.unseen
	l.offset = 0
	for _, m := range messages {
		l.add(m)
	}
	l.offset, l.unseen = offset, unseen
	l.clamp()
}

func (l *messageLog) prepend(older []store.Message) {
	offset, unseen := l.offset, l.unseen
	l.offset = 0
	room := maxHeld - len(l.entries)
	if len(older) == 0 || room <= 0 {
		l.complete = true
	}
	for _, m := range older[max(len(older)-max(room, 0), 0):] {
		l.add(m)
	}
	l.offset, l.unseen = offset, unseen
	l.clamp()
}

func (l *messageLog) trim() {
	if extra := len(l.entries) - maxHeld; extra > 0 {
		l.entries = slices.Delete(l.entries, 0, extra)
	}
	l.clamp()
}

func (l *messageLog) total() int {
	total := 0
	for _, e := range l.entries {
		total += len(e.lines)
	}
	return total
}

func (l *messageLog) clamp() {
	l.offset = min(l.offset, max(l.total()-l.height, 0))
	if l.offset <= 0 {
		l.offset, l.unseen = 0, 0
	}
}

func (l *messageLog) up() (wantsOlder bool) {
	l.offset += max(l.height-1, 1)
	l.clamp()
	return !l.complete && l.offset >= l.total()-l.height
}

func (l *messageLog) down() {
	l.offset -= max(l.height-1, 1)
	l.clamp()
}

func (l *messageLog) oldest() int64 {
	if len(l.entries) == 0 {
		return 0
	}
	return l.entries[0].message.ID
}

func (l *messageLog) visible() []string {
	need := l.height + l.offset
	var tail []string
	for i := len(l.entries) - 1; i >= 0 && len(tail) < need; i-- {
		tail = append(slices.Clone(l.entries[i].lines), tail...)
	}
	end := max(len(tail)-l.offset, 0)
	return tail[max(end-l.height, 0):end]
}
