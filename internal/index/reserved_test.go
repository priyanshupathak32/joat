package index

import "testing"

func TestReservedOnWindows(t *testing.T) {
	for p, want := range map[string]string{
		"CON": "CON", "prn": "prn", "Aux": "Aux", "nul": "nul", "conin$": "conin$", "CONOUT$": "CONOUT$",
		"com1": "com1", "COM9": "COM9", "lpt1": "lpt1", "LPT9.txt": "LPT9.txt",
		"com\u00b9": "com\u00b9", "LPT\u00b2.x": "LPT\u00b2.x", "com\u00b3": "com\u00b3",
		"aux.c": "aux.c", "nul.tar.gz": "nul.tar.gz", "nul .txt": "nul .txt",
		"src/aux.c": "aux.c", "nul/readme": "nul", "a/con/b": "con",

		"": "", "console": "", "null": "", "auxiliary.c": "", "com": "", "com0": "", "com10": "", "lpt": "", "lpt\u2074": "",
		"my.con": "", ".nul": "", "x/com1x": "", " nul": "", "co/n": "", "con-1": "", "\u0441on": "", // a Cyrillic first letter
	} {
		if got := ReservedOnWindows(p); got != want {
			t.Errorf("%q: %q, want %q", p, got, want)
		}
	}
}

// Old repositories may hold such names, so the format rules must keep accepting them.
func TestReservedNamesStayReadable(t *testing.T) {
	for _, p := range []string{"src/aux.c", "NUL", "com1/x"} {
		if err := ValidatePath(p); err != nil {
			t.Error(err)
		}
	}
}
