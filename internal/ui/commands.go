package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

const (
	unknownCommand = "Unknown command. Try /help"
	userCommands   = "/nick name"
	adminCommands  = userCommands + "   /room name   /delete nick [count]   /ban nick   /unban nick"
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

func (a *app) command(cmd Command, typed string) tea.Cmd {
	account := a.account
	simple := func(usage string, act func(argument string) error) tea.Cmd {
		if len(cmd.Args) != 1 {
			a.notice = "Usage: " + usage
			return nil
		}
		return a.start(func() finished {
			return finished{typed: typed, notice: done, err: act(cmd.Args[0])}
		})
	}
	switch cmd.Name {
	case "help":
		a.notice = userCommands
		if account.Admin {
			a.notice = adminCommands
		}
		a.forget(typed)
		return nil
	case "nick":
		return a.rename(cmd, typed)
	case "delete":
		return a.deleteLast(cmd, typed)
	case "room":
		return simple("/room name", func(name string) error { return a.chat.CreateRoom(a.ctx, account, name) })
	case "ban":
		return simple("/ban nick", func(nick string) error { return a.chat.Ban(a.ctx, account, nick) })
	case "unban":
		return simple("/unban nick", func(nick string) error { return a.chat.Unban(a.ctx, account, nick) })
	default:
		a.notice = unknownCommand
		return nil
	}
}

func (a *app) rename(cmd Command, typed string) tea.Cmd {
	if len(cmd.Args) != 1 {
		a.notice = "Usage: /nick name"
		return nil
	}
	account := a.account
	return a.start(func() finished {
		renamed, err := a.chat.Rename(a.ctx, account, cmd.Args[0])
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
		a.notice = "Usage: /delete nick [count]"
		return nil
	}
	account, room := a.account, a.room.ID
	return a.start(func() finished {
		return finished{typed: typed, notice: done, err: a.chat.DeleteLast(a.ctx, account, room, cmd.Args[0], count)}
	})
}
