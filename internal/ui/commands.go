package ui

import "strings"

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
