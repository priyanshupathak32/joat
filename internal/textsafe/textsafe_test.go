package textsafe

import "testing"

// The tricky characters are built from code points so this source holds none of them.
func TestQuote(t *testing.T) {
	bidi := string(rune(0x202e))
	tests := []struct{ name, in, want string }{
		{"plain", "a.txt", `"a.txt"`},
		{"windows path keeps single backslashes", `C:\elsewhere\x.txt`, `"C:\elsewhere\x.txt"`},
		{"spaces and accents", "with space/caf" + string(rune(0xe9)), `"with space/caf` + string(rune(0xe9)) + `"`},
		{"newline", "x\ny", `"x\ny"`},
		{"escape byte", "a" + string(rune(0x1b)) + "[2Kb", `"a\x1b[2Kb"`},
		{"bidi override", "evil" + bidi + "txt", `"evil\u202etxt"`},
		{"invalid utf-8", "bad\x9bbyte", `"bad\x9bbyte"`},
		{"embedded quote", `a"b`, `"a\"b"`},
		{"line separator", "a" + string(rune(0x2028)) + "b", `"a\u2028b"`},
	}
	for _, tt := range tests {
		if got := Quote(tt.in); got != tt.want {
			t.Errorf("%s: Quote(%q) = %s, want %s", tt.name, tt.in, got, tt.want)
		}
	}
}

func TestClean(t *testing.T) {
	if !Clean("ok name.txt") || Clean("tab\there") || Clean("bad\x9b") {
		t.Error("Clean gave a wrong answer")
	}
}
