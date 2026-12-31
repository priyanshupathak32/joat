// Package refs reads and moves JoAT's branch references and HEAD (ADR 0014).
//
//	<repo>/HEAD                  "ref: refs/heads/<branch>\n"   which branch is current
//	<repo>/refs/heads/<branch>   "<commit id>\n"                the newest commit on it
//
// A branch file is the one place JoAT changes a file in place, so moving it is guarded by
// a lock file and a compare against the value the caller expects (Update).
package refs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
)

const (
	headFile   = "HEAD"
	headPrefix = "ref: refs/heads/"
)

// ErrLocked is returned by Update and Delete when the branch's lock file already exists.
var ErrLocked = errors.New("branch is locked")

// ErrMoved is returned by Update and Delete when the branch no longer points where the caller expected.
var ErrMoved = errors.New("branch moved")

// ErrCorrupt is returned when HEAD or a branch file does not follow the format.
var ErrCorrupt = errors.New("reference is corrupt")

// ValidBranch reports whether name is acceptable as a branch name: a single valid path
// component (the same rule as a file name, so it is safe to join to a path), not ending
// in ".lock" (that suffix is the lock file) and not starting with "-" (it would look
// like a command-line flag).
func ValidBranch(name string) error {
	if err := index.ValidateComponent(name); err != nil {
		return fmt.Errorf("invalid branch name %q: %w", name, err)
	}
	if strings.HasSuffix(name, ".lock") || strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid branch name %q: it ends in .lock or starts with a dash", name)
	}
	return nil
}

// Head returns the name of the current branch. A missing HEAD file means the default
// branch (repositories made before commits existed have none). A HEAD that holds a bare
// commit ID (a "detached" HEAD) is refused until checkout exists.
func Head(repoDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(repoDir, headFile))
	if errors.Is(err, os.ErrNotExist) {
		return repo.DefaultBranch, nil
	}
	if err != nil {
		return "", fmt.Errorf("read HEAD: %w", err)
	}
	text := string(data)
	if body, ok := strings.CutSuffix(text, "\n"); ok && store.ValidID(body) {
		return "", errors.New("HEAD holds a commit ID (detached HEAD), which is not supported yet")
	}
	rest, ok := strings.CutPrefix(text, headPrefix)
	if !ok {
		return "", fmt.Errorf("%w: HEAD is not %q followed by a branch name", ErrCorrupt, strings.TrimSuffix(headPrefix, "/"))
	}
	name, ok := strings.CutSuffix(rest, "\n")
	if !ok {
		return "", fmt.Errorf("%w: HEAD does not end with a newline", ErrCorrupt)
	}
	if err := ValidBranch(name); err != nil {
		return "", fmt.Errorf("%w: HEAD: %v", ErrCorrupt, err)
	}
	return name, nil
}

func branchPath(repoDir, name string) string {
	return filepath.Join(repoDir, "refs", "heads", name)
}

// Branch returns the commit ID the branch points to. found is false (and err nil) when the
// branch has no commits yet. A branch file that is not exactly "<id>\n" is corrupt.
func Branch(repoDir, name string) (id string, found bool, err error) {
	if err := ValidBranch(name); err != nil {
		return "", false, err
	}
	path := branchPath(repoDir, name)
	// A link could lead to a file without an end, and a pipe never answers (ADR 0039).
	if fi, err := os.Lstat(path); err == nil && !repo.PlainFile(path, fi) {
		return "", false, fmt.Errorf("%w: branch %s is not a plain file", ErrCorrupt, name)
	}
	data, err := readFileRetry(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read branch %s: %w", name, err)
	}
	id, ok := strings.CutSuffix(string(data), "\n")
	if !ok || !store.ValidID(id) {
		return "", false, fmt.Errorf("%w: branch %s does not hold exactly one commit ID and a newline", ErrCorrupt, name)
	}
	return id, true, nil
}

// Update moves the branch to newID, but only if it currently points to oldID (oldID ""
// means the branch must not exist yet). It takes the lock file <branch>.lock with an
// exclusive create, re-reads the branch while holding it, writes the new value into the
// lock file, syncs it, and renames it over the branch file, which also releases the lock.
//
// If the lock file exists it returns ErrLocked at once (no waiting); if the branch is not
// at oldID it returns ErrMoved and changes nothing. A crash while the lock is held leaves
// the lock file behind: the error then names it so the person can delete it.
func Update(repoDir, name, oldID, newID string) error {
	if err := ValidBranch(name); err != nil {
		return err
	}
	if !store.ValidID(newID) || (oldID != "" && !store.ValidID(oldID)) {
		return errors.New("update branch: invalid commit ID")
	}
	path := branchPath(repoDir, name)
	lock := path + ".lock"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("update branch %s: %w", name, err)
	}
	// O_EXCL makes the create fail if the file exists, so exactly one process gets the lock.
	f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%w: another commit is in progress, or a crash left %s; delete it if no joat is running", ErrLocked, lock)
	}
	if err != nil {
		return fmt.Errorf("update branch %s: %w", name, err)
	}
	done := false
	defer func() {
		if !done {
			f.Close() // already closed on the normal path; a second Close only returns an error
			os.Remove(lock)
		}
	}()

	cur, found, err := Branch(repoDir, name)
	if err != nil {
		return err
	}
	if (oldID == "" && found) || (oldID != "" && (!found || cur != oldID)) {
		return fmt.Errorf("%w: %s changed while committing; run the command again", ErrMoved, name)
	}
	_, werr := f.WriteString(newID + "\n")
	serr := f.Sync()
	cerr := f.Close()
	if werr != nil || serr != nil || cerr != nil {
		return fmt.Errorf("update branch %s: %w", name, errors.Join(werr, serr, cerr))
	}
	if err := renameOver(lock, path); err != nil {
		return fmt.Errorf("update branch %s: %w", name, err)
	}
	done = true
	return nil
}

// CheckUpdate reports, without changing anything, whether Update(repoDir, name, oldID, ...)
// would be refused right now: ErrLocked if the lock file exists (another commit, or a crash
// left it), ErrMoved if the branch is not at oldID. It is a preflight for callers that must
// change other things (working files) before calling Update and want to find a stale lock
// first. It is not a reservation: another process can still take the lock afterwards, so
// Update remains the only authority.
func CheckUpdate(repoDir, name, oldID string) error {
	if err := ValidBranch(name); err != nil {
		return err
	}
	lock := branchPath(repoDir, name) + ".lock"
	if _, err := os.Lstat(lock); err == nil {
		return fmt.Errorf("%w: another commit is in progress, or a crash left %s; delete it if no joat is running", ErrLocked, lock)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check branch %s: %w", name, err)
	}
	cur, found, err := Branch(repoDir, name)
	if err != nil {
		return err
	}
	if (oldID == "" && found) || (oldID != "" && (!found || cur != oldID)) {
		return fmt.Errorf("%w: %s changed; run the command again", ErrMoved, name)
	}
	return nil
}

// readFileRetry is os.ReadFile with a few quick retries on any error other than "does not
// exist". On Windows, opening a file at the instant another process renames over it fails
// with a sharing violation; a retry a few milliseconds later succeeds.
func readFileRetry(path string) ([]byte, error) {
	var data []byte
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		data, err = os.ReadFile(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return data, err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, err
}

// renameOver renames src onto dst. On Windows a rename onto a file that another process
// has open for reading fails for a moment, so a few quick retries are made; elsewhere the
// first attempt succeeds.
func renameOver(src, dst string) error {
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = os.Rename(src, dst); err == nil {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}

// ErrExists is returned by Create when the branch already exists.
var ErrExists = errors.New("branch already exists")

// ErrNoCommits is returned by Create when the current branch has no commit to point at.
var ErrNoCommits = errors.New("the current branch has no commits yet")

// List returns the names of the branches that have a file, sorted bytewise (ADR 0016).
// Lock files, folders, anything that is not a regular file and names ValidBranch refuses
// are skipped; a branch file that does not hold exactly "<id>\n" fails the call.
func List(repoDir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(repoDir, "refs", "heads"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list branches: %w", err)
	}
	var names []string
	for _, e := range entries { // ReadDir returns entries sorted by file name
		if !e.Type().IsRegular() || ValidBranch(e.Name()) != nil {
			continue
		}
		if _, found, err := Branch(repoDir, e.Name()); err != nil {
			return nil, err
		} else if found {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// Create makes branch name point at the commit the current branch points at, and returns
// that commit ID. HEAD is not changed. It refuses an invalid name, an existing branch and
// a current branch with no commits.
func Create(repoDir, name string) (string, error) {
	if err := ValidBranch(name); err != nil {
		return "", err
	}
	// ValidBranch refuses ".lock"; where case is ignored, "dev.LOCK" is the lock file of dev too.
	// Only new names are refused, so that an old branch of that name can still be used.
	if strings.HasSuffix(strings.ToLower(name), ".lock") {
		return "", fmt.Errorf("invalid branch name %q: it ends in .lock", name)
	}
	if index.ReservedOnWindows(name) != "" {
		return "", fmt.Errorf("invalid branch name %q: it is reserved for a device on Windows", name)
	}
	if index.ForbiddenOnWindows(name) != "" {
		return "", fmt.Errorf("invalid branch name %q: it has a character that Windows does not allow", name)
	}
	cur, err := Head(repoDir)
	if err != nil {
		return "", err
	}
	id, found, err := Branch(repoDir, cur)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("%w: commit first, then create a branch", ErrNoCommits)
	}
	// Before Branch, which on some systems opens Dev when asked for dev.
	if stored, err := Spelling(repoDir, name); err != nil {
		return "", err
	} else if stored != "" && stored != name {
		return "", fmt.Errorf("%w: %s (it differs from %s only in letter case)", ErrExists, stored, name)
	}
	if _, exists, err := Branch(repoDir, name); err != nil {
		return "", err
	} else if exists {
		return "", fmt.Errorf("%w: %s", ErrExists, name)
	}
	if err := Update(repoDir, name, "", id); err != nil {
		if errors.Is(err, ErrLocked) {
			return "", fmt.Errorf("%w: another branch command is running for %s, or a crash left %s.lock in refs/heads", ErrLocked, name, name)
		}
		if errors.Is(err, ErrMoved) { // lost a race with another creator of the same name
			return "", fmt.Errorf("%w: %s", ErrExists, name)
		}
		return "", err
	}
	return id, nil
}

// Spelling returns the name under which a branch is stored: name itself if there is such a
// branch, else one that differs from it only in letter case, else "". On Windows and usually
// on macOS both spellings open the same file (ADR 0030). It reads names only, so a damaged
// branch file does not matter.
func Spelling(repoDir, name string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(repoDir, "refs", "heads"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("list branches: %w", err)
	}
	other := ""
	for _, e := range entries {
		if e.Name() == name {
			return name, nil
		}
		if strings.EqualFold(e.Name(), name) && ValidBranch(e.Name()) == nil {
			other = e.Name()
		}
	}
	return other, nil
}

// SetHead makes HEAD name the given branch. It writes a temp file and renames it over HEAD,
// so a crash never leaves a half-written HEAD. It does not check that the branch exists.
func SetHead(repoDir, name string) error {
	if err := ValidBranch(name); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(repoDir, "HEAD-tmp-*")
	if err != nil {
		return fmt.Errorf("write HEAD: %w", err)
	}
	tmpName := tmp.Name()
	_, werr := tmp.WriteString(headPrefix + name + "\n")
	merr := tmp.Chmod(0o644)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, merr, serr, cerr); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("write HEAD: %w", err)
	}
	if err := renameOver(tmpName, filepath.Join(repoDir, headFile)); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("write HEAD: %w", err)
	}
	return nil
}

// ErrCurrent is returned by Delete for the branch HEAD names.
var ErrCurrent = errors.New("cannot delete the current branch")

// IsCurrent reports whether name is the current branch, also when it is another spelling of
// it: a different letter case, or any alias the file system resolves to the same file (a
// Windows short name, another Unicode form on macOS).
func IsCurrent(repoDir, name string) (bool, error) {
	cur, err := Head(repoDir)
	if err != nil {
		return false, err
	}
	if strings.EqualFold(cur, name) {
		return true, nil
	}
	a, err := os.Stat(branchPath(repoDir, cur))
	if errors.Is(err, os.ErrNotExist) { // no commits yet, so no file
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check branch %s: %w", cur, err)
	}
	b, err := os.Stat(branchPath(repoDir, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check branch %s: %w", name, err)
	}
	return os.SameFile(a, b), nil
}

// Delete removes the branch, but only if it is not current and still points at oldID. It
// holds the same lock as Update meanwhile, so a commit to the branch and its deletion can
// never both succeed: the later one gets ErrLocked or ErrMoved. It does not check whether the
// branch is merged: that is the caller's job.
func Delete(repoDir, name, oldID string) error {
	return deleteBranch(repoDir, name, oldID, func() {})
}

// deleteBranch is Delete with a hook that runs once the lock is held, so that a test can
// change the branch or HEAD at the moment a check made too early would miss it.
func deleteBranch(repoDir, name, oldID string, locked func()) (err error) {
	if err := ValidBranch(name); err != nil {
		return err
	}
	if !store.ValidID(oldID) {
		return errors.New("delete branch: invalid commit ID")
	}
	path := branchPath(repoDir, name)
	lock := path + ".lock"
	f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%w: a commit is in progress, or a crash left %s; delete it if no joat is running", ErrLocked, lock)
	}
	if err != nil {
		return fmt.Errorf("delete branch %s: %w", name, err)
	}
	f.Close()
	defer func() {
		lerr := removeRetry(lock)
		if lerr == nil || errors.Is(lerr, os.ErrNotExist) {
			return
		}
		lerr = fmt.Errorf("the lock file is still there; delete it: %w", lerr)
		if err == nil {
			err = fmt.Errorf("branch %s was deleted, but %w", name, lerr)
		} else {
			err = fmt.Errorf("%w; also, %w", err, lerr)
		}
	}()

	locked()
	if current, err := IsCurrent(repoDir, name); err != nil {
		return err
	} else if current {
		return fmt.Errorf("%w: %s", ErrCurrent, name)
	}
	cur, found, err := Branch(repoDir, name)
	if err != nil {
		return err
	}
	if !found || cur != oldID {
		return fmt.Errorf("%w: %s changed while deleting; run the command again", ErrMoved, name)
	}
	if err := removeRetry(path); err != nil {
		return fmt.Errorf("delete branch %s: %w", name, err)
	}
	return nil
}

// removeRetry is os.Remove with the retries of renameOver, for the same reason.
func removeRetry(path string) error {
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}
