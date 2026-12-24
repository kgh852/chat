package ui

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kgh852/chat/internal/store"
)

const continuation = "  "

var (
	korea     = time.FixedZone("KST", 9*60*60)
	faint     = lipgloss.NewStyle().Faint(true)
	bold      = lipgloss.NewStyle().Bold(true)
	nickNames = []lipgloss.Style{
		lipgloss.NewStyle().Foreground(lipgloss.Green),
		lipgloss.NewStyle().Foreground(lipgloss.Yellow),
		lipgloss.NewStyle().Foreground(lipgloss.Blue),
		lipgloss.NewStyle().Foreground(lipgloss.Magenta),
		lipgloss.NewStyle().Foreground(lipgloss.Cyan),
	}
)

func fit(line string, width int) string {
	used := ansi.StringWidth(line)
	if used > width {
		line = cut(line, width)
		used = ansi.StringWidth(line)
	}
	return line + strings.Repeat(" ", max(width-used, 0))
}

func cut(line string, width int) string {
	if len(line) <= width {
		return line
	}
	return ansi.Truncate(line, max(width, 0), "")
}

func rule(width int) string {
	return faint.Render(strings.Repeat("─", max(width, 0)))
}

func messageLines(m store.Message, width int) []string {
	name := nickNames[int(m.UserID)%len(nickNames)].Render(m.Nickname)
	head := faint.Render(m.At.In(korea).Format("15:04")) + " " + name + " "
	wrapped := ansi.Wrap(head+m.Body, max(width-len(continuation), 1), "")
	lines := strings.Split(wrapped, "\n")
	for i := range lines {
		if i > 0 {
			lines[i] = continuation + strings.TrimLeft(lines[i], " ")
		}
		lines[i] = cut(lines[i], width)
	}
	return lines
}

func cutAll(lines []string, width int) []string {
	for i := range lines {
		lines[i] = cut(lines[i], width)
	}
	return lines
}
