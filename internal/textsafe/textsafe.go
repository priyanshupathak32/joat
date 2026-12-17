// Package textsafe makes file names safe to print in a terminal. A file name is
// attacker-controlled text: it can hold an ESC byte (moves the cursor and overwrites
// earlier lines), a newline (adds a fake line) or a Unicode format character such as the
// right-to-left override (reverses the text that follows).
package textsafe

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Unsafe reports characters that can change what a terminal shows: control characters
// and Unicode format characters (category Cf).
func Unsafe(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// Clean reports whether s is valid UTF-8 without any unsafe character.
func Clean(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, Unsafe)
}

// Quote returns s in double quotes for use in an error message. A clean name is wrapped
// as it is (so Windows paths keep single backslashes); anything else is shown in Go
// escaped form, for example "a\x1b[2Kb" or "x\ny".
func Quote(s string) string {
	if Clean(s) && !strings.Contains(s, `"`) {
		return `"` + s + `"`
	}
	return strconv.QuoteToGraphic(s)
}
