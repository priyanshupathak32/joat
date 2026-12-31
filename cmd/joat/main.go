// Command joat is the JoAT version control CLI.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/priyanshupathak32/joat/internal/checkout"
	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/diff"
	"github.com/priyanshupathak32/joat/internal/fsck"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/merge"
	"github.com/priyanshupathak32/joat/internal/operation"
	"github.com/priyanshupathak32/joat/internal/oplock"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/remove"
	"github.com/priyanshupathak32/joat/internal/repack"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/stage"
	"github.com/priyanshupathak32/joat/internal/status"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
	"github.com/priyanshupathak32/joat/internal/viz"
)

const usage = `usage:
  joat init [dir]                create a repository in dir (default: current directory)
  joat add <path>...             stage files and folders (run from the repository root)
  joat rm [--cached] [-r] <path>...  delete files and stage the deletion; --cached keeps the files, -r allows folders
  joat ls-files [-s]             list staged paths; -s adds mode and object ID
  joat status                    show what will be committed, what is not staged, and untracked files
  joat hash-object [-w] <file>   print the object ID of a file; -w also stores it in the repository
  joat write-tree                store the staged files as tree objects and print the root tree ID
  joat commit -m <message>       commit the staged files; author from JOAT_AUTHOR_NAME and JOAT_AUTHOR_EMAIL
                                 (during a merge, -m may be left out)
  joat log [--oneline] [-n N]    show the history of the current branch (all parents), children before parents
  joat branch [name]             list branches (* marks the current one), or create name at the current commit
  joat branch -d <name>          delete a branch whose commits are all in the current branch
  joat diff [--staged]           show line changes: working folder vs staged, or with --staged, staged vs last commit
  joat fsck                      check that the repository is consistent (objects, branches, HEAD, index)
  joat repack                    move all objects into one compact file; nothing is thrown away
  joat viz [--objects] [-n N]    print the commit graph (and with --objects trees, blobs, index) as a Mermaid diagram
  joat merge [-m msg] <branch>   merge a branch into the current one: up to date, fast-forward, or a merge commit; marks overlapping lines
  joat merge --abort             undo a merge that stopped on conflicts or was interrupted
  joat merge-base <branch> <branch>  print the best common ancestor commit of two branches
  joat checkout <branch>         switch to a branch (refuses if you have uncommitted changes or untracked files in the way)
  joat checkout -b <name>        create a branch at the current commit and switch to it, keeping uncommitted changes
  joat checkout --abort          undo a checkout that was interrupted (for example by a crash)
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

// changesRepository reports whether a command writes the index, a branch, HEAD, the merge
// record or the working folder, and so must hold the operation lock (ADR 0029). Commands that
// only read, or only add objects, run without it.
func changesRepository(args []string) bool {
	switch args[0] {
	case "add", "rm", "commit", "checkout", "merge", "repack":
		return true
	case "branch":
		return len(args) > 1 // with no argument it only lists
	}
	return false
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return usageError(usage)
	}
	if changesRepository(args) {
		// Outside a repository there is nothing to lock; the command reports that itself. Any
		// other error stops here: the command must not go on without the lock.
		root, err := repo.Check(".")
		if err != nil && !errors.Is(err, repo.ErrNotRepo) {
			return err
		}
		if err == nil {
			release, err := oplock.Acquire(root)
			if err != nil {
				return err
			}
			defer release()
			// After an interrupted checkout or merge only its undo may change anything (ADR
			// 0036). The two --abort commands check for themselves that it is their turn.
			if len(args) != 2 || args[1] != "--abort" || args[0] != "checkout" && args[0] != "merge" {
				if err := checkout.CheckUnfinished(root); err != nil {
					return err
				}
			}
		}
	}
	switch args[0] {
	case "init":
		return initRepo(args[1:], stdout)
	case "add":
		return add(args[1:], stdout)
	case "rm":
		return rmCmd(args[1:], stdout)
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
	case "log":
		return logCmd(args[1:], stdout)
	case "branch":
		return branchCmd(args[1:], stdout)
	case "checkout":
		return checkoutCmd(args[1:], stdout)
	case "diff":
		return diffCmd(args[1:], stdout)
	case "fsck":
		return fsckCmd(args[1:], stdout)
	case "repack":
		return repackCmd(args[1:], stdout)
	case "viz":
		return vizCmd(args[1:], stdout)
	case "merge":
		return mergeCmd(args[1:], stdout)
	case "merge-base":
		return mergeBaseCmd(args[1:], stdout)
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

// rmCmd implements "joat rm [--cached] [-r] <path>..." (ADR 0027). Options come first; a file
// whose name starts with a dash is given as ./-name.
func rmCmd(args []string, stdout io.Writer) error {
	var opt remove.Options
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "--cached":
			opt.Cached = true
		case "-r":
			opt.Recursive = true
		default:
			return usageError(fmt.Sprintf("unknown option %s\n%s", textsafe.Quote(args[0]), usage))
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return usageError(usage)
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") { // an option after a path would otherwise look like a file
			return usageError(fmt.Sprintf("option %s must come before the paths\n%s", textsafe.Quote(a), usage))
		}
	}
	res, err := remove.Remove(".", args, opt)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed %d from the index, deleted %d from the working folder\n", res.Unstaged, res.Deleted)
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
	if err := showUnfinished(stdout); err != nil {
		return err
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
	if err := showMerge(res.Branch, stdout); err != nil {
		return err
	}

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

// showUnfinished tells status readers about an interrupted checkout or merge (ADR 0036). status holds
// no lock, so the command may also be running right now. A record that makes no sense is shown,
// but does not stop status, which is needed to see what state the files are in.
func showUnfinished(stdout io.Writer) error {
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	rec, complete, err := checkout.Unfinished(root)
	switch {
	case errors.Is(err, operation.ErrCorrupt) || errors.Is(err, checkout.ErrUnclear):
		fmt.Fprintf(stdout, "Warning: %s\n", sanitize(err.Error()))
	case err != nil:
		return err
	case rec != nil && !complete:
		fmt.Fprintf(stdout, "A %s of '%s' did not finish: undo it with %s (unless it is still running).\n", rec.Command, display(rec.Target), rec.AbortCommand())
	}
	return nil
}

// showMerge tells status readers about a merge that stopped on conflicts (ADR 0026).
func showMerge(current string, stdout io.Writer) error {
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	st, err := commit.ReadPendingMerge(root) // status holds no lock, so it must not clean up
	if err != nil || st == nil {
		return err
	}
	if !st.Ready {
		fmt.Fprintf(stdout, "A merge of '%s' was interrupted: undo it with joat merge --abort.\n", display(st.Branch))
		return nil
	}
	ix, err := index.Read(root)
	if err != nil {
		return err
	}
	open, err := commit.Unresolved(root, st, ix, current)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Merging '%s' (joat commit to finish, joat merge --abort to undo).\n", display(st.Branch))
	if len(open) > 0 {
		fmt.Fprintf(stdout, "Unresolved (%d):\n", len(open))
		for _, p := range open {
			fmt.Fprintf(stdout, "  %s\n", display(p))
		}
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

// logCmd implements "joat log [--oneline] [-n N]" (ADR 0015, amended by ADR 0022). It shows
// every commit reachable from the branch, children before parents. The history is read
// completely first (to get the order), so a damaged ancestor is reported before anything
// is printed.
func logCmd(args []string, stdout io.Writer) error {
	oneline, limit := false, 0
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--oneline":
			if oneline {
				return usageError(usage)
			}
			oneline = true
		case "-n":
			if i+1 >= len(args) || limit != 0 {
				return usageError(usage)
			}
			i++
			// Digits only: Atoi alone would also take "+2".
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 || strings.Trim(args[i], "0123456789") != "" {
				return usageError(usage)
			}
			limit = n
		default:
			return usageError(usage)
		}
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	tip, err := commit.ReadTip(root)
	if err != nil {
		return err
	}
	out := &stickyWriter{w: stdout}
	if tip.Commit == "" {
		fmt.Fprintf(out, "No commits yet on branch %s.\n", display(tip.Branch))
		return logResult(out.err)
	}
	first := true
	err = commit.Walk(root, tip.Commit, limit, func(id string, c commit.Commit) error {
		if oneline {
			subject, _, _ := strings.Cut(strings.TrimSpace(c.Message), "\n")
			fmt.Fprintf(out, "%s %s\n", shortID(id), displayLine(subject))
			return out.err
		}
		if !first {
			fmt.Fprintln(out)
		}
		first = false
		fmt.Fprintf(out, "commit %s\n", id)
		if len(c.Parents) > 1 {
			fmt.Fprintf(out, "Merge: %s\n", strings.Join(c.Parents[1:], " "))
		}
		fmt.Fprintf(out, "Author: %s <%s>\n", display(c.Author.Name), display(c.Author.Email))
		fmt.Fprintf(out, "Date:   %s\n\n", c.When().Format("Mon Jan 2 15:04:05 2006 -0700"))
		for _, line := range strings.Split(strings.TrimSuffix(c.Message, "\n"), "\n") {
			if line == "" {
				fmt.Fprintln(out)
			} else {
				fmt.Fprintf(out, "    %s\n", displayLine(line))
			}
		}
		return out.err
	})
	return logResult(err)
}

// displayLine is display for one line of a commit message. A tab is a control character, but
// ordinary in pasted code, so it is shown as four spaces instead of getting the line quoted.
func displayLine(line string) string { return display(strings.ReplaceAll(line, "\t", "    ")) }

// shortID is the abbreviated form of an object ID used by "log --oneline": its first 12 hex
// characters. M001-L2 (hexid.Short) is meant to replace it.
func shortID(id string) string { return id[:12] }

// stickyWriter remembers the first write error, so code that prints many lines can check once.
type stickyWriter struct {
	w   io.Writer
	err error
}

func (s *stickyWriter) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.w.Write(p)
	s.err = err
	return n, err
}

// logResult turns a closed reader (for example "joat log | head" on Windows) into a quiet
// stop; any other error is reported. On Linux and macOS a write to a closed standard output
// pipe ends the process with SIGPIPE before this runs, which is equally quiet.
func logResult(err error) error {
	if isBrokenPipe(err) {
		return nil
	}
	return err
}

// isBrokenPipe reports whether err means the reading end of the output closed.
func isBrokenPipe(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.ErrClosedPipe) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	var errno syscall.Errno
	// Windows: ERROR_BROKEN_PIPE (109) and ERROR_NO_DATA (232).
	return runtime.GOOS == "windows" && errors.As(err, &errno) && (errno == 109 || errno == 232)
}

// commitCmd implements "joat commit -m <message>". The author comes from two environment
// variables; there is no config file yet (ADR 0014), and nothing is guessed.
func commitCmd(args []string, stdout io.Writer) error {
	message := ""
	switch {
	case len(args) == 2 && args[0] == "-m" && args[1] != "":
		message = args[1]
	case len(args) == 2 && args[0] == "-m":
		// An empty -m is refused here, so that during a merge it is not read as "not given".
		return errors.New("the commit message is empty")
	case len(args) == 0:
		// Only a merge has a message of its own.
		root, err := repo.Check(".")
		if err != nil {
			return err
		}
		if st, err := commit.PendingMerge(root); err != nil {
			return err
		} else if st == nil {
			return usageError(usage)
		}
	default:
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
	res, err := commit.Do(root, commit.Input{Author: author, Message: message, Now: time.Now()})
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

// branchCmd implements "joat branch [name]" (ADR 0016): with no argument it lists the
// branches, with one it creates a branch at the current commit. HEAD never changes.
//
// "joat branch -d <name>" deletes a branch the current one already contains (ADR 0028).
func branchCmd(args []string, stdout io.Writer) error {
	remove := len(args) == 2 && args[0] == "-d"
	if len(args) > 1 && !remove || len(args) == 1 && args[0] == "-d" {
		return usageError(usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	if remove {
		id, err := commit.DeleteBranch(root, args[1])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "deleted branch %s (was %s)\n", display(args[1]), shortID(id))
		return nil
	}
	if len(args) == 1 {
		id, err := refs.Create(root, args[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "created branch %s at %s\n", display(args[0]), shortID(id))
		return nil
	}
	cur, err := refs.Head(root)
	if err != nil {
		return err
	}
	names, err := refs.List(root)
	if err != nil {
		return err
	}
	for _, n := range names {
		mark := "  "
		if n == cur {
			mark = "* "
		}
		fmt.Fprintln(stdout, mark+display(n))
	}
	return nil
}

// mergeCmd implements "joat merge [-m message] <branch>" (ADR 0023, ADR 0024): already up to
// date, a fast-forward, or a merge commit. The author (needed only for a merge commit) comes
// from the same two environment variables as "joat commit".
func mergeCmd(args []string, stdout io.Writer) error {
	if len(args) == 1 && args[0] == "--abort" {
		res, err := merge.Abort(".", func(kept []checkout.Copy) {
			for _, c := range kept {
				fmt.Fprintf(stdout, "kept a copy of your version of %s; to see it: joat cat-file %s\n", display(c.Path), c.ID)
			}
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Merge of '%s' aborted (%d restored, %d removed)\n", display(res.Branch), res.Written, res.Removed)
		for _, p := range res.Unstaged {
			fmt.Fprintf(stdout, "unstaged %s (it clashed with a restored file and no longer exists)\n", display(p))
		}
		return nil
	}
	message := ""
	if len(args) == 3 && args[0] == "-m" {
		message, args = args[1], args[2:]
		if message == "" {
			return usageError(usage)
		}
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") { // "merge -m" alone, or an unknown option
		return usageError(usage)
	}
	// The author is optional here: only a merge commit needs one, and Merge says so itself.
	var author commit.Identity
	author.Name, author.Email = os.Getenv("JOAT_AUTHOR_NAME"), os.Getenv("JOAT_AUTHOR_EMAIL")
	res, err := merge.Merge(".", args[0], merge.Options{Author: author, Message: message, Now: time.Now()})
	if err != nil {
		return err
	}
	switch {
	case res.UpToDate:
		fmt.Fprintln(stdout, "Already up to date.")
	case res.Merged:
		fmt.Fprintf(stdout, "Merge made: branch '%s' now at %s (merged '%s'; %d written, %d removed)\n",
			display(res.Current), shortID(res.To), display(res.Branch), res.Written, res.Removed)
	default:
		fmt.Fprintf(stdout, "Fast-forward: branch '%s' moved to %s (merged '%s'; %d written, %d removed)\n",
			display(res.Current), shortID(res.To), display(res.Branch), res.Written, res.Removed)
	}
	return nil
}

// mergeBaseCmd implements "joat merge-base <branch> <branch>" (ADR 0022): it prints the best
// common ancestor commit of the two branches. It exists to test and to teach the ancestry
// code that "merge" is built on. Nothing is written.
func mergeBaseCmd(args []string, stdout io.Writer) error {
	if len(args) != 2 {
		return usageError(usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	var tips [2]string
	for i, name := range args {
		id, found, err := refs.Branch(root, name)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("branch %s has no commits (or does not exist)", display(name))
		}
		tips[i] = id
	}
	base, err := commit.MergeBase(root, tips[0], tips[1])
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, base)
	return nil
}

// checkoutCmd implements "joat checkout <branch>" (ADR 0017).
func checkoutCmd(args []string, stdout io.Writer) error {
	if len(args) == 2 && args[0] == "-b" { // create the branch first (ADR 0028)
		if err := checkout.CreateAndSwitch(".", args[1]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Switched to a new branch '%s'\n", display(args[1]))
		return nil
	}
	if len(args) == 1 && args[0] == "--abort" {
		res, err := checkout.Abort(".", operation.Checkout)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Checkout of '%s' undone, still on '%s' (%d restored, %d removed)\n", display(res.Target), display(res.Branch), res.Written, res.Removed)
		return nil
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return usageError(usage)
	}
	res, err := checkout.Switch(".", args[0])
	if err != nil {
		return err
	}
	if res.Already {
		fmt.Fprintf(stdout, "Already on '%s'\n", display(res.Branch))
		return nil
	}
	fmt.Fprintf(stdout, "Switched to branch '%s'\n", display(res.Branch))
	return nil
}

// maxDiffBytes is the largest file diff will read on either side (ADR 0018).
const maxDiffBytes = 1 << 20

// diffCmd implements "joat diff [--staged]" (ADR 0018).
func diffCmd(args []string, stdout io.Writer) error {
	staged := false
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "--staged":
		staged = true
	default:
		return usageError(usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	st, err := status.Compute(".")
	if err != nil {
		return err
	}
	ix, err := index.Read(root)
	if err != nil {
		return err
	}
	blob := func(id string) (string, error) {
		b, err := store.ReadBlobUpTo(root, id, maxDiffBytes)
		if errors.Is(err, store.ErrTooLarge) {
			return "", diff.ErrTooLarge
		}
		return string(b), err
	}
	// Each side is (text, present). A side that is absent is shown as /dev/null.
	type side func() (string, bool, error)
	fromBlob := func(id string) side {
		return func() (string, bool, error) { s, err := blob(id); return s, true, err }
	}
	absent := func() (string, bool, error) { return "", false, nil }
	var committed map[string]string
	if staged && st.HasCommits {
		tip, err := commit.ReadTip(root)
		if err != nil {
			return err
		}
		if committed, err = tree.Flatten(root, tip.Tree); err != nil {
			return err
		}
	}

	type pair struct {
		path     string
		old, new side
	}
	var pairs []pair
	if staged {
		for _, p := range st.Added {
			e, ok := ix.Get(p)
			if !ok {
				return changedWhileRunning(p)
			}
			pairs = append(pairs, pair{p, absent, fromBlob(e.ID)})
		}
		for _, p := range st.Changed {
			e, ok := ix.Get(p)
			old, had := committed[p]
			if !ok || !had {
				return changedWhileRunning(p)
			}
			pairs = append(pairs, pair{p, fromBlob(old), fromBlob(e.ID)})
		}
		for _, p := range st.Removed {
			old, had := committed[p]
			if !had {
				return changedWhileRunning(p)
			}
			pairs = append(pairs, pair{p, fromBlob(old), absent})
		}
	} else {
		paths := append(slices.Clone(st.Modified), st.Deleted...)
		slices.Sort(paths)
		for _, p := range paths {
			e, ok := ix.Get(p)
			if !ok {
				return changedWhileRunning(p)
			}
			pairs = append(pairs, pair{p, fromBlob(e.ID), workingFile(p)})
		}
	}
	slices.SortStableFunc(pairs, func(a, b pair) int { return strings.Compare(a.path, b.path) })

	w := &stickyWriter{w: stdout}
	for _, pr := range pairs {
		out, err := pairDiff(pr.path, pr.old, pr.new)
		if err == nil && out == "" {
			continue
		}
		fmt.Fprintln(w, diffEscape("diff --joat a/"+pr.path+" b/"+pr.path))
		if err != nil {
			// One unreadable or oversized file does not hide the others.
			fmt.Fprintln(w, "cannot show changes: "+sanitize(err.Error()))
			continue
		}
		for _, line := range strings.SplitAfter(out, "\n") {
			if line != "" {
				fmt.Fprintln(w, diffEscape(strings.TrimSuffix(line, "\n")))
			}
		}
	}
	return logResult(w.err)
}

// pairDiff reads both sides of one path and returns its unified diff ("" if equal).
func pairDiff(path string, oldSide, newSide func() (string, bool, error)) (string, error) {
	oldText, oldOK, err := oldSide()
	if err != nil {
		return "", err
	}
	newText, newOK, err := newSide()
	if err != nil {
		return "", err
	}
	oldName, newName := "a/"+path, "b/"+path
	if !oldOK {
		oldName = "/dev/null"
	}
	if !newOK {
		newName = "/dev/null"
	}
	out, err := diff.Unified(oldName, newName, oldText, newText)
	if err == nil && out == "" && oldOK != newOK {
		// An empty file that was added or removed has no lines to show, but it did change.
		out = "--- " + oldName + "\n+++ " + newName + "\n"
	}
	return out, err
}

func changedWhileRunning(path string) error {
	return fmt.Errorf("%s changed while diff was running; run it again", textsafe.Quote(path))
}

// diffEscape makes one line of diff output safe to print. Unlike display it keeps the
// leading marker and tabs, and escapes only the unsafe characters (a CR from a CRLF file
// shows as \r), so the other characters of the line stay readable.
func diffEscape(line string) string {
	var sb strings.Builder
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRuneInString(line[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&sb, "\\x%02x", line[i])
		case r != '\t' && textsafe.Unsafe(r):
			q := strconv.QuoteToGraphic(string(r))
			sb.WriteString(q[1 : len(q)-1])
		default:
			sb.WriteString(line[i : i+size])
		}
		i += size
	}
	return sb.String()
}

// workingFile returns the current content of a working path (relative to the repository
// root, which is the current folder). It is absent when the path, or a folder above it,
// is gone or is no longer a folder or a plain file; a link anywhere on the way is an error,
// so nothing outside the repository is ever read. The file is opened once and checked
// against the earlier Lstat (as status does), then read through a limit.
func workingFile(p string) func() (string, bool, error) {
	return func() (string, bool, error) {
		if checkout.CannotExist(p) {
			return "", false, nil
		}
		parts := strings.Split(p, "/")
		for i := 1; i < len(parts); i++ {
			fi, err := os.Lstat(strings.Join(parts[:i], "/"))
			if errors.Is(err, os.ErrNotExist) {
				return "", false, nil
			}
			if err != nil {
				return "", false, err
			}
			switch {
			case fi.IsDir() && fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0:
				// a real folder: keep walking down
			case fi.Mode().IsRegular():
				return "", false, nil // a plain file where a folder was: the tracked file is gone
			default:
				return "", false, errors.New("a link or special file in the path")
			}
		}
		fi, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		if fi.IsDir() {
			return "", false, nil // a folder where the file was
		}
		os.SameFile(fi, fi) // pin the file's identity now: on Windows Go reads it lazily, after a swap
		if !fi.Mode().IsRegular() {
			return "", false, errors.New("not a regular file")
		}
		if fi.Size() > maxDiffBytes {
			return "", false, diff.ErrTooLarge
		}
		f, err := os.Open(p)
		if err != nil {
			return "", false, err
		}
		defer f.Close()
		if fi2, err := f.Stat(); err != nil || !os.SameFile(fi, fi2) {
			return "", false, errors.New("changed while being read")
		}
		b, err := io.ReadAll(io.LimitReader(f, maxDiffBytes+1))
		if err != nil {
			return "", false, err
		}
		if len(b) > maxDiffBytes {
			return "", false, diff.ErrTooLarge
		}
		return string(b), true, nil
	}
}

// vizCmd implements "joat viz [--objects] [-n N]" (ADR 0020). The whole diagram is built in
// memory first, so an error never leaves half a diagram on stdout.
func vizCmd(args []string, stdout io.Writer) error {
	var o viz.Options
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--objects":
			if o.Objects {
				return usageError(usage)
			}
			o.Objects = true
		case "-n":
			if i+1 >= len(args) || o.Commits != 0 {
				return usageError(usage)
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 || strings.Trim(args[i], "0123456789") != "" {
				return usageError(usage)
			}
			if n > viz.MaxCommits {
				return fmt.Errorf("-n is at most %d", viz.MaxCommits)
			}
			o.Commits = n
		default:
			return usageError(usage)
		}
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	var b bytes.Buffer
	if err := viz.Graph(root, o, &b); err != nil {
		return err
	}
	_, err = stdout.Write(b.Bytes())
	return logResult(err)
}

// errNotAllPacked makes "joat repack" fail if it had to leave something behind that is damaged
// or could not be deleted. What it did is done all the same.
var errNotAllPacked = errors.New("not everything could be packed or cleaned up")

// repackCmd moves all objects into one pack and says what it could not do.
func repackCmd(args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return usageError(usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	res, err := repack.Run(root)
	if err != nil {
		return err
	}
	w := &stickyWriter{w: stdout}
	if res.Pack == "" {
		fmt.Fprintln(w, "nothing to pack")
	} else {
		fmt.Fprintf(w, "packed %d objects into %s/%s (%d bytes)\n", res.Objects, store.PacksDir, res.Pack, res.Size)
		fmt.Fprintf(w, "deleted %d loose files and %d old packs (%d bytes)\n", res.Loose, res.Packs, res.Freed)
	}
	for _, u := range res.Unreadable {
		fmt.Fprintln(w, "not packed, could not be read:", display(u))
	}
	for _, k := range res.Kept {
		fmt.Fprintln(w, "not deleted:", display(k))
	}
	if n := len(res.Unreadable) + len(res.Kept); n > 0 {
		return fmt.Errorf("%w: %d left as they were (see above); run joat repack again when the cause is gone", errNotAllPacked, n)
	}
	return w.err
}

// fsckCmd implements "joat fsck" (ADR 0019). It prints every problem, then fails if there was one.
func fsckCmd(args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return usageError(usage)
	}
	root, err := repo.Check(".")
	if err != nil {
		return err
	}
	rep, err := fsck.Check(root)
	if err != nil {
		return err
	}
	w := &stickyWriter{w: stdout}
	fmt.Fprintf(w, "checked %d objects (%d blobs, %d trees, %d commits", rep.Objects(), rep.Blobs, rep.Trees, rep.Commits)
	if rep.Damaged > 0 {
		fmt.Fprintf(w, ", %d damaged", rep.Damaged)
	}
	fmt.Fprintln(w, ")")
	for _, p := range rep.Problems {
		fmt.Fprintln(w, "problem:", display(p))
	}
	if rep.Hidden > 0 {
		fmt.Fprintf(w, "problem: %d more about folder entries, not shown\n", rep.Hidden)
	}
	for _, n := range rep.Notes {
		fmt.Fprintln(w, "note:", display(n))
	}
	if rep.Unreachable > 0 {
		fmt.Fprintf(w, "note: %d objects are not reachable from any branch or the index (normal after a refused or interrupted command)\n", rep.Unreachable)
	}
	if n := len(rep.Strays); n > 0 {
		shown := rep.Strays[:min(n, 5)]
		quoted := make([]string, len(shown))
		for i, s := range shown {
			quoted[i] = textsafe.Quote(s)
		}
		fmt.Fprintf(w, "note: %d unexpected files in objects/ (leftover temp files?): %s\n", n, strings.Join(quoted, ", "))
	}
	if len(rep.Problems) > 0 { // checked first: a closed pipe must not turn damage into success
		return fmt.Errorf("%w: %d found", fsck.ErrInconsistent, rep.Found())
	}
	if w.err != nil {
		return logResult(w.err)
	}
	fmt.Fprintln(w, "no problems found")
	return logResult(w.err)
}
