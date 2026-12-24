package text

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestClean(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "안녕 hello", "안녕 hello"},
		{"escape", "a\x1b[2Jb", "a[2Jb"},
		{"clipboard", "\x1b]52;c;aGk=\x07x", "]52;c;aGk=x"},
		{"c1", "a\u009b31mb", "a31mb"},
		{"bidi", "a\u202eb", "ab"},
		{"newlines", "a\r\nb\tc", "a b c"},
		{"line separator", "a\u2028b", "a b"},
		{"invalid utf8", "a\xffb", "ab"},
		{"decomposed hangul", "\u1112\u1161\u11ab", "한"},
		{"emoji family", "👨‍👩‍👧", "👨‍👩‍👧"},
		{"mark pile", "a" + strings.Repeat("\u0335", 50), "a" + strings.Repeat("\u0335", 4)},
		{"joined mark pile", "a" + strings.Repeat("\u0335\u200d", 50), "a\u0335\u200d\u0335\u200d"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Clean(c.in, 500); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestCleanLimitsRunes(t *testing.T) {
	if got := utf8.RuneCountInString(Clean(strings.Repeat("한", 501), 500)); got != 500 {
		t.Errorf("%d runes", got)
	}
}

func FuzzClean(f *testing.F) {
	for _, seed := range []string{"a\x1b[2J", "\u1112\u1161", "👨‍👩‍👧", "a\u0344\u0335\u0301", "\xff\u202e"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		once := Clean(in, 500)
		if !utf8.ValidString(once) {
			t.Fatalf("invalid UTF-8 from %q", in)
		}
		for _, r := range once {
			if unicode.Is(unicode.Cc, r) || (unicode.Is(unicode.Cf, r) && r != '\u200d') {
				t.Fatalf("%U survived in %q", r, in)
			}
		}
		if twice := Clean(once, 500); twice != once {
			t.Fatalf("not stable: %q then %q", once, twice)
		}
	})
}
