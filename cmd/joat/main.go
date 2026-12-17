// Command joat is the JoAT version control CLI.
package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
)

const usage = `usage:
  joat init [dir]                create a repository in dir (default: current directory)
  joat add <path>...             stage files and folders (run from the repository root)
  joat ls-files [-s]             list staged paths; -s adds mode and object ID
  joat status                    show staged, modified, deleted and untracked files
  joat hash-object [-w] <file>   print the object ID of a file; -w also stores it in the repository
  joat cat-file <id>             print the content of a stored object`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "joat:", sanitize(err.Error()))
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("%s", usage)
	}
	switch args[0] {
	case "init":
		return initRepo(args[1:], stdout)
	case "add":
		return add(args[1:], stdout)
	case "ls-files":
		return lsFiles(args[1:], stdout)
	case "status":
		return showStatus(args[1:], stdout)
	case "hash-object":
		return hashObject(args[1:], stdout)
	case "cat-file":
		return catFile(args[1:], stdout)
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}

func initRepo(args []string, stdout io.Writer) error {
	dir := "."
	if len(args) > 1 {
		return fmt.Errorf("%s", usage)
	}
	if len(args) == 1 {
		dir = args[0]
		if dir == "" || strings.HasPrefix(dir, "-") {
			return fmt.Errorf("invalid directory %q\n%s", dir, usage)
		}
	}
	root, err := repo.Init(dir)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Initialised empty joat repository in %s\n", root)
	return nil
}

func add(args []string, stdout io.Writer) error {
	res, err := stage.Add(".", args)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "staged %d new, %d modified, %d unchanged", res.New, res.Modified, res.Unchanged)
	if res.Replaced > 0 {
		fmt.Fprintf(stdout, ", %d replaced (file/folder change)", res.Replaced)
	}
	fmt.Fprintln(stdout)
	return nil
}

// unsafeRune reports characters that can change what a terminal shows: control
// characters (an ESC byte can move the cursor and overwrite earlier lines) and Unicode
// format characters (such as the right-to-left override U+202E, which reverses text).
func unsafeRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// display returns a file name ready to print. A name with an unsafe character or invalid
// UTF-8 is shown in Go quoted form ("a\x1b[2Kb") so a file name cannot rewrite the
// output. Normal names, including spaces and non-ASCII letters, are printed as they are.
func display(p string) string {
	if !utf8.ValidString(p) || strings.ContainsFunc(p, unsafeRune) {
		return strconv.QuoteToGraphic(p)
	}
	return p
}

// sanitize makes an error message safe to print: it keeps newlines and tabs (usage text
// has them) and replaces every other unsafe character with \uXXXX (or \UXXXXXXXX), and
// every invalid UTF-8 byte with \xNN. Error messages can contain file names. A name that
// itself contains a newline can still add a line to an error message from add (known gap,
// ADR 0011).
func sanitize(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&sb, "\\x%02x", s[i])
		case r == '\n' || r == '\t' || !unsafeRune(r):
			sb.WriteRune(r)
		case r < 0x10000:
			fmt.Fprintf(&sb, "\\u%04x", r)
		default:
			fmt.Fprintf(&sb, "\\U%08x", r)
		}
		i += size
	}
	return sb.String()
}

func lsFiles(args []string, stdout io.Writer) error {
	long := false
	if len(args) == 1 && args[0] == "-s" {
		long = true
		args = nil
	}
	if len(args) != 0 {
		return fmt.Errorf("%s", usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	ix, err := index.Read(root)
	if err != nil {
		return err
	}
	for _, e := range ix.Entries() {
		if long {
			fmt.Fprintf(stdout, "%s %s %s\n", e.Mode, e.ID, display(e.Path))
		} else {
			fmt.Fprintln(stdout, display(e.Path))
		}
	}
	return nil
}

func showStatus(args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return fmt.Errorf("%s", usage)
	}
	res, err := status.Compute(".")
	if err != nil {
		return err
	}
	sections := []struct {
		title string
		paths []string
	}{
		{"Staged", res.Staged},
		{"Modified since staging", res.Modified},
		{"Deleted since staging", res.Deleted},
		{"Untracked", res.Untracked},
	}
	printed := false
	for _, s := range sections {
		if len(s.paths) == 0 {
			continue
		}
		printed = true
		fmt.Fprintf(stdout, "%s (%d):\n", s.title, len(s.paths))
		for _, p := range s.paths {
			fmt.Fprintf(stdout, "  %s\n", display(p))
		}
	}
	if !printed {
		fmt.Fprintln(stdout, "Nothing staged, no untracked files.")
	}
	if res.Skipped > 0 {
		fmt.Fprintf(stdout, "(%d items skipped: links, special files or names that cannot be staged)\n", res.Skipped)
	}
	return nil
}

func hashObject(args []string, stdout io.Writer) error {
	write := false
	if len(args) > 0 && args[0] == "-w" {
		write = true
		args = args[1:]
	}
	if len(args) != 1 {
		return fmt.Errorf("%s", usage)
	}
	content, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	if !write {
		fmt.Fprintln(stdout, store.HashBlob(content))
		return nil
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	id, err := store.WriteBlob(root, content)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, id)
	return nil
}

func catFile(args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("%s", usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	content, err := store.ReadBlob(root, args[0])
	if err != nil {
		return err
	}
	_, err = stdout.Write(content)
	return err
}
