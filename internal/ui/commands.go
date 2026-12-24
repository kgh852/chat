package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

const (
	unknownCommand = "Unknown command. Try /help"
	openRoomFirst  = "Open a room first."
	done           = "Done."
)

type Command struct {
	Name string
	Args []string
}

func ParseInput(line string) (cmd Command, isCommand bool) {
	rest, isCommand := strings.CutPrefix(strings.TrimSpace(line), "/")
	if !isCommand {
		return Command{}, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return Command{Args: []string{}}, true
	}
	return Command{Name: strings.ToLower(fields[0]), Args: fields[1:]}, true
}

func (a *app) helpLines() []string {
	lines := []string{
		"/new name          make a room",
		"/join code         enter a room with its invite code",
		"/dm nick           start a direct chat",
		"/nick name         change your nickname",
		"/leave             leave this room",
		"",
		faint.Render("room owner"),
		"/invite            show the invite code",
		"/invite new        change the invite code",
		"/kick nick         remove someone and change the code",
		"/delete nick [n]   delete their last n messages",
		"/close room name   delete this room",
	}
	if a.account.Admin {
		lines = append(lines, "", faint.Render("admin"), "/ban nick   /unban nick   /delete nick [n]")
	}
	return lines
}

func (a *app) commandLine(typed string) tea.Cmd {
	cmd, ok := ParseInput(typed)
	if !ok {
		a.notice = unknownCommand
		return nil
	}
	return a.command(cmd, typed)
}

func (a *app) command(cmd Command, typed string) tea.Cmd {
	account, rest := a.account, strings.Join(cmd.Args, " ")
	needs := func(valid bool, usage string, run func() tea.Cmd) tea.Cmd {
		if !valid {
			a.notice = "Usage: " + usage
			return nil
		}
		return run()
	}
	one := len(cmd.Args) == 1
	switch cmd.Name {
	case "help":
		a.helping, a.notice = true, ""
		a.forget(a.room.ID, typed)
		return nil
	case "new":
		return needs(rest != "", "/new name", func() tea.Cmd { return a.createRoom(rest, typed) })
	case "join":
		return needs(rest != "", "/join code", func() tea.Cmd { return a.joinRoom(rest, typed) })
	case "dm":
		return needs(one, "/dm nick", func() tea.Cmd { return a.openDirect(rest, typed) })
	case "nick":
		return needs(one, "/nick name", func() tea.Cmd { return a.rename(rest, typed) })
	case "ban":
		return needs(one, "/ban nick", func() tea.Cmd {
			return a.simple(typed, func() error { return a.chat.Ban(a.ctx, account, rest) })
		})
	case "unban":
		return needs(one, "/unban nick", func() tea.Cmd {
			return a.simple(typed, func() error { return a.chat.Unban(a.ctx, account, rest) })
		})
	case "invite", "kick", "delete", "leave", "close":
		if a.atHome() {
			a.notice = openRoomFirst
			return nil
		}
		return a.roomCommand(cmd, rest, typed, needs)
	default:
		a.notice = unknownCommand
		return nil
	}
}

func (a *app) roomCommand(cmd Command, rest, typed string, needs func(bool, string, func() tea.Cmd) tea.Cmd) tea.Cmd {
	account, room := a.account, a.room
	switch cmd.Name {
	case "invite":
		return needs(rest == "" || rest == "new", "/invite [new]", func() tea.Cmd {
			show := a.chat.InviteCode
			if rest == "new" {
				show = a.chat.RenewCode
			}
			return a.start(func() finished {
				code, err := show(a.ctx, account, room.ID)
				return finished{typed: typed, notice: inviteNotice(code), err: err}
			})
		})
	case "kick":
		return needs(len(cmd.Args) == 1, "/kick nick", func() tea.Cmd {
			return a.start(func() finished {
				code, err := a.chat.Kick(a.ctx, account, room.ID, rest)
				return finished{typed: typed, notice: "Removed. New invite code: " + code, err: err}
			})
		})
	case "leave":
		return needs(rest == "", "/leave", func() tea.Cmd {
			return a.exit(typed, "You left the room.", func() error { return a.chat.LeaveRoom(a.ctx, account, room.ID) })
		})
	case "close":
		sameName := rest != "" && rest == strings.Join(strings.Fields(room.Name), " ")
		return needs(sameName, "/close "+room.Name, func() tea.Cmd {
			return a.exit(typed, "The room is gone.", func() error { return a.chat.CloseRoom(a.ctx, account, room.ID) })
		})
	default:
		return a.deleteLast(cmd, typed)
	}
}

func inviteNotice(code string) string {
	return "Invite code: " + code
}

func (a *app) simple(typed string, act func() error) tea.Cmd {
	return a.start(func() finished { return finished{typed: typed, notice: done, err: act()} })
}

func (a *app) exit(typed, notice string, act func() error) tea.Cmd {
	return a.start(func() finished { return finished{typed: typed, notice: notice, exit: true, err: act()} })
}

func (a *app) enterNew(typed string, act func() (id int64, notice string, err error)) tea.Cmd {
	account := a.account
	return a.start(func() finished {
		id, notice, err := act()
		if err != nil {
			return finished{err: err}
		}
		rooms, _ := a.chat.Rooms(a.ctx, account)
		return finished{typed: typed, notice: notice, open: id, rooms: rooms}
	})
}

func (a *app) createRoom(name, typed string) tea.Cmd {
	account := a.account
	return a.enterNew(typed, func() (int64, string, error) {
		id, code, err := a.chat.CreateRoom(a.ctx, account, name)
		return id, inviteNotice(code), err
	})
}

func (a *app) joinRoom(code, typed string) tea.Cmd {
	account := a.account
	return a.enterNew(typed, func() (int64, string, error) {
		id, err := a.chat.JoinRoom(a.ctx, account, code)
		return id, "", err
	})
}

func (a *app) openDirect(nickname, typed string) tea.Cmd {
	account := a.account
	return a.enterNew(typed, func() (int64, string, error) {
		id, err := a.chat.OpenDirect(a.ctx, account, strings.TrimSpace(nickname))
		return id, "", err
	})
}

func (a *app) rename(name, typed string) tea.Cmd {
	account := a.account
	return a.start(func() finished {
		renamed, err := a.chat.Rename(a.ctx, account, name)
		return finished{typed: typed, account: &renamed, notice: fmt.Sprintf("You are now %s.", renamed.Nickname), err: err}
	})
}

func (a *app) deleteLast(cmd Command, typed string) tea.Cmd {
	count, valid := 1, len(cmd.Args) == 1
	if len(cmd.Args) == 2 {
		n, err := strconv.Atoi(cmd.Args[1])
		count, valid = n, err == nil && n > 0
	}
	if !valid {
		a.notice = "Usage: /delete nick [n]"
		return nil
	}
	account, room := a.account, a.room.ID
	return a.simple(typed, func() error { return a.chat.DeleteLast(a.ctx, account, room, cmd.Args[0], count) })
}
