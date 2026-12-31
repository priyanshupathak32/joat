package index

import "strings"

// ReservedOnWindows returns the first part of slash path p that Windows takes for a device,
// or "" if there is none (ADR 0031). Writing to a file called NUL there succeeds and stores
// nothing. It is not part of ValidatePath, which also runs when an index or a tree is read: a
// repository that already holds such a name must stay readable.
func ReservedOnWindows(p string) string {
	for part := range strings.SplitSeq(p, "/") {
		if isDevice(part) {
			return part
		}
	}
	return ""
}

// isDevice reports whether Windows, in any version, may take name for a device: the names
// below in any letter case, also with an extension (nul.txt, aux.tar.gz) and with spaces
// before it ("nul .txt"). Newer versions allow some of these.
func isDevice(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	port, ok := strings.CutPrefix(base, "COM")
	if !ok {
		port, ok = strings.CutPrefix(base, "LPT")
	}
	if !ok {
		return false
	}
	switch port { // Windows reads the superscript digits 1 to 3 as digits
	case "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
		return true
	}
	return false
}

// ForbiddenOnWindows returns the first part of slash path p with a character that Windows does
// not allow in a file name, or "" if there is none (ADR 0034). ValidatePath already refuses
// the others (backslash, colon, NUL, line breaks) for every use; these are, like the reserved
// names, refused only for new paths.
func ForbiddenOnWindows(p string) string {
	for part := range strings.SplitSeq(p, "/") {
		if strings.ContainsFunc(part, func(r rune) bool { return r < ' ' || strings.ContainsRune(`<>"|?*`, r) }) {
			return part
		}
	}
	return ""
}
