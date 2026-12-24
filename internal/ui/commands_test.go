package ui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestParseInput(t *testing.T) {
	for line, want := range map[string]Command{
		"/nick mina":        {"nick", []string{"mina"}},
		"/delete  mina  3 ": {"delete", []string{"mina", "3"}},
		"/HELP":             {"help", []string{}},
		"/":                 {"", []string{}},
	} {
		got, ok := ParseInput(line)
		if !ok || got.Name != want.Name || !slices.Equal(got.Args, want.Args) {
			t.Errorf("%q = %+v, %v", line, got, ok)
		}
	}
	for _, line := range []string{"hello", "a /nick b", ""} {
		if _, ok := ParseInput(line); ok {
			t.Errorf("%q taken as a command", line)
		}
	}
}

func TestUnknownCommandIsNotSent(t *testing.T) {
	f := &fakeChat{}
	d := inRoom(t, f)
	d.typeText("/bna mina")
	d.press(tea.KeyEnter)
	d.until("error", func() bool { return d.shows("Unknown command") })
	d.settle()
	if len(f.sentSoFar()) != 0 {
		t.Errorf("sent %q", f.sentSoFar())
	}
	if !d.shows("> /bna mina") {
		t.Error("typed command lost")
	}
}

func TestNickCommand(t *testing.T) {
	d := inRoom(t, &fakeChat{})
	d.typeText("/nick jun")
	d.press(tea.KeyEnter)
	d.until("renamed", func() bool { return d.shows("You are now jun.") })
	if d.shows("> /nick") {
		t.Error("input not cleared")
	}
}

func TestHelpCommand(t *testing.T) {
	d := inRoom(t, &fakeChat{})
	d.typeText("/help")
	d.press(tea.KeyEnter)
	d.until("help", func() bool { return d.shows("/nick name") })
	if d.shows("/ban nick") {
		t.Error("admin commands shown to a user")
	}
}
