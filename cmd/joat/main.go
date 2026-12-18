// Command joat is the JoAT version control CLI.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

const usage = `usage:
  joat init [dir]                create a repository in dir (default: current directory)
  joat add <path>...             stage files and folders (run from the repository root)
  joat ls-files [-s]             list staged paths; -s adds mode and object ID
  joat status                    show what will be committed, what is not staged, and untracked files
  joat hash-object [-w] <file>   print the object ID of a file; -w also stores it in the repository
  joat write-tree                store the staged files as tree objects and print the root tree ID
  joat commit -m <message>       commit the staged files; author from JOAT_AUTHOR_NAME and JOAT_AUTHOR_EMAIL
  joat cat-file <id>             print a stored blob, list a stored tree, or show a stored commit`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		var ue usageError
		if errors.As(err, &ue) {
			// Fixed help text plus names already quoted by textsafe.Quote: safe as it is.
			fmt.Fprintln(os.Stderr, "joat:", string(ue))
		} else {
			fmt.Fprintln(os.Stderr, "joat:", sanitize(err.Error()))
		}
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return usageError(usage)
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
	case "write-tree":
		return writeTree(args[1:], stdout)
	case "commit":
		return commitCmd(args[1:], stdout)
	case "cat-file":
		return catFile(args[1:], stdout)
	default:
		return usageError(fmt.Sprintf("unknown command %s\n%s", textsafe.Quote(args[0]), usage))
	}
}

func initRepo(args []string, stdout io.Writer) error {
	dir := "."
	if len(args) > 1 {
		return usageError(usage)
	}
	if len(args) == 1 {
		dir = args[0]
		if dir == "" || strings.HasPrefix(dir, "-") {
			return usageError(fmt.Sprintf("invalid directory %s\n%s", textsafe.Quote(dir), usage))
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

// display returns a file name ready to print. A name with an unsafe character or invalid
// UTF-8 is shown in Go quoted form ("a\x1b[2Kb") so a file name cannot rewrite the
// output. Normal names, including spaces and non-ASCII letters, are printed as they are.
func display(p string) string {
	if !textsafe.Clean(p) {
		return strconv.QuoteToGraphic(p)
	}
	return p
}

// usageError is an error whose text is the help message (fixed text, plus argument names
// already quoted with textsafe.Quote). main prints it as it is, newlines included.
type usageError string

func (e usageError) Error() string { return string(e) }

// sanitize makes the text of any other error safe to print. Such errors can contain file
// names, including names inside wrapped operating-system errors (a *fs.PathError prints the
// raw path), so every unsafe character, newlines and tabs included, is replaced by an escape:
// \n and \t, \uXXXX (or \UXXXXXXXX) for other characters, \xNN for invalid UTF-8 bytes.
func sanitize(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&sb, "\\x%02x", s[i])
		case r == '\n':
			sb.WriteString(`\n`)
		case r == '\t':
			sb.WriteString(`\t`)
		case !textsafe.Unsafe(r):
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
		return usageError(usage)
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
		return usageError(usage)
	}
	res, err := status.Compute(".")
	if err != nil {
		return err
	}
	header := "On branch " + display(res.Branch)
	if !res.HasCommits {
		header += ", no commits yet"
	}
	fmt.Fprintln(stdout, header)

	// Each group merges several lists into one list sorted by path, one label per line.
	type line struct{ path, label string }
	group := func(title string, parts ...[]line) {
		var all []line
		for _, p := range parts {
			all = append(all, p...)
		}
		if len(all) == 0 {
			return
		}
		slices.SortStableFunc(all, func(a, b line) int { return strings.Compare(a.path, b.path) })
		fmt.Fprintf(stdout, "%s (%d):\n", title, len(all))
		for _, l := range all {
			if l.label == "" {
				fmt.Fprintf(stdout, "  %s\n", display(l.path))
				continue
			}
			fmt.Fprintf(stdout, "  %-9s %s\n", l.label, display(l.path))
		}
	}
	label := func(paths []string, text string) []line {
		out := make([]line, len(paths))
		for i, p := range paths {
			out[i] = line{p, text}
		}
		return out
	}
	if len(res.Added)+len(res.Changed)+len(res.Removed) == 0 {
		fmt.Fprintln(stdout, "Nothing to commit.")
	}
	group("To be committed", label(res.Added, "new:"), label(res.Changed, "modified:"), label(res.Removed, "deleted:"))
	group("Not staged", label(res.Modified, "modified:"), label(res.Deleted, "deleted:"))
	group("Untracked", label(res.Untracked, ""))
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
		return usageError(usage)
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
		return usageError(usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	kind, err := store.KindOf(root, args[0])
	if err != nil {
		return err
	}
	switch kind {
	case store.KindTree:
		return catTree(root, args[0], stdout)
	case store.KindCommit:
		return catCommit(root, args[0], stdout)
	}
	content, err := store.ReadBlob(root, args[0])
	if err != nil {
		return err
	}
	_, err = stdout.Write(content)
	return err
}

// catCommit prints the fields of a commit. Every free-text field (names, email, message
// lines) goes through display, so a commit cannot rewrite the terminal.
func catCommit(root, id string, stdout io.Writer) error {
	c, err := commit.Read(root, id)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "tree %s\n", c.Tree)
	for _, p := range c.Parents {
		fmt.Fprintf(stdout, "parent %s\n", p)
	}
	fmt.Fprintf(stdout, "author %s <%s> %d %s\n\n", display(c.Author.Name), display(c.Author.Email), c.Time, c.Zone)
	for _, line := range strings.Split(strings.TrimSuffix(c.Message, "\n"), "\n") {
		fmt.Fprintln(stdout, display(line))
	}
	return nil
}

// commitCmd implements "joat commit -m <message>". The author comes from two environment
// variables; there is no config file yet (ADR 0014), and nothing is guessed.
func commitCmd(args []string, stdout io.Writer) error {
	if len(args) != 2 || args[0] != "-m" {
		return usageError(usage)
	}
	var author commit.Identity
	for _, v := range []struct {
		name string
		dst  *string
	}{{"JOAT_AUTHOR_NAME", &author.Name}, {"JOAT_AUTHOR_EMAIL", &author.Email}} {
		val, ok := os.LookupEnv(v.name)
		if !ok || val == "" {
			return fmt.Errorf("set %s to say who is committing", v.name)
		}
		*v.dst = val
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	res, err := commit.Do(root, commit.Input{Author: author, Message: args[1], Now: time.Now()})
	if err != nil {
		return err
	}
	label := res.Branch
	if res.Parent == "" {
		label += " (root-commit)"
	}
	subject, _, _ := strings.Cut(strings.TrimSpace(res.Message), "\n") // first real line of the stored message
	fmt.Fprintf(stdout, "[%s] %s %s\n", display(label), res.ID, display(subject))
	return nil
}

// catTree prints one line per entry: mode, kind, ID, then the name (made safe to print).
func catTree(root, id string, stdout io.Writer) error {
	entries, err := tree.Read(root, id)
	if err != nil {
		return err
	}
	for _, e := range entries {
		kind := store.KindBlob
		if e.Mode == tree.ModeDir {
			kind = store.KindTree
		}
		fmt.Fprintf(stdout, "%s %s %s %s\n", e.Mode, kind, e.ID, display(e.Name))
	}
	return nil
}

func writeTree(args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return usageError(usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	ix, err := index.Read(root)
	if err != nil {
		return err
	}
	id, err := tree.Build(root, ix)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, id)
	return nil
}
