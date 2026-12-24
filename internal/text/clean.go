package text

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	joiner            = '\u200d'
	emptyBraille      = '\u2800'
	maxMarksInARow    = 4
	carriageReturnEOL = "\r\n"
)

func Clean(s string, maxRunes int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), carriageReturnEOL, "\n")
	s = strings.Map(printable, s)
	s = limitMarks(norm.NFC.String(limitMarks(s)))
	return firstRunes(s, maxRunes)
}

func Blank(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return !unicode.IsSpace(r) && r != joiner && r != emptyBraille &&
			!unicode.In(r, unicode.M, unicode.Other_Default_Ignorable_Code_Point)
	})
}

func printable(r rune) rune {
	switch {
	case r == '\n' || r == '\r' || r == '\t' || unicode.In(r, unicode.Zl, unicode.Zp):
		return ' '
	case r == joiner:
		return r
	case unicode.In(r, unicode.Cc, unicode.Cf):
		return -1
	default:
		return r
	}
}

func limitMarks(s string) string {
	run := 0
	return strings.Map(func(r rune) rune {
		if r != joiner && !unicode.In(r, unicode.M) {
			run = 0
			return r
		}
		run++
		if run > maxMarksInARow {
			return -1
		}
		return r
	}, s)
}

func firstRunes(s string, limit int) string {
	count := 0
	for i := range s {
		if count == limit {
			return s[:i]
		}
		count++
	}
	return s
}
