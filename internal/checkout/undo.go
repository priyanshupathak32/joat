package checkout

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/commit"
	"github.com/priyanshupathak32/joat/internal/index"
	"github.com/priyanshupathak32/joat/internal/mergestate"
	"github.com/priyanshupathak32/joat/internal/operation"
	"github.com/priyanshupathak32/joat/internal/refs"
	"github.com/priyanshupathak32/joat/internal/repo"
	"github.com/priyanshupathak32/joat/internal/store"
	"github.com/priyanshupathak32/joat/internal/textsafe"
	"github.com/priyanshupathak32/joat/internal/tree"
)

// This file undoes a checkout, or a merge without conflicts, that was interrupted (ADR 0036).

// ErrUnfinished is returned for every command that would change a repository in which a
// checkout or merge was interrupted.
var ErrUnfinished = errors.New("a command was interrupted")

// ErrUnclear is returned when HEAD and the branch are neither as before the recorded command
// nor as after it.
var ErrUnclear = errors.New("a command was interrupted, and HEAD or the branch was changed since")

// ErrNothingToAbort is returned by Abort when nothing is unfinished.
var ErrNothingToAbort = errors.New("there is nothing for this command to undo")

// ErrEdited is returned by Abort when it would have to delete or replace something that is
// not a version of the file from either commit.
var ErrEdited = errors.New("these were changed after the command was interrupted, or are in the way")

// BeforeChange is called before every change that Change or Abort makes to the disk. It is a
// variable so that tests, also those of package merge, can end the command at any of them.
var BeforeChange = func() {}

// tempPrefix starts the name of the temp files of the command with this token.
func tempPrefix(token string) string {
	if token == "" {
		return ".joat-tmp-"
	}
	return ".joat-tmp-" + token + "-"
}

// Unfinished returns the record of an interrupted command of the repository at repoDir, or
// nil. complete means that it had done everything except delete its record. It only reads.
func Unfinished(repoDir string) (rec *operation.Record, complete bool, err error) {
	rec, err = operation.Read(repoDir)
	if err != nil || rec == nil {
		return nil, false, err
	}
	head, err := refs.Head(repoDir)
	if err != nil {
		return nil, false, err
	}
	// The last thing to move is HEAD for a checkout, and the current branch for a merge.
	if rec.Command == operation.Checkout && head == rec.Target {
		return rec, true, nil // whatever became of the branch it came from
	}
	tip, _, err := refs.Branch(repoDir, rec.Branch) // "" if it has no commits
	if err != nil {
		was := "it had no commits, so there was no such file"
		if rec.Commit != "" {
			was = "it was at commit " + rec.Commit
		}
		return nil, false, fmt.Errorf("a command was interrupted (joat %s %s), and to undo it branch %s must be readable (%s): make it readable and try again; or, without the undo, %s: %w",
			rec.Command, textsafe.Quote(rec.Target), textsafe.Quote(rec.Branch), was, acceptAdvice(repoDir), err)
	}
	if rec.Command == operation.Merge && head == rec.Branch && tip == rec.TargetCommit {
		return rec, true, nil
	}
	if head != rec.Branch || tip != rec.Commit {
		at := func(id string) string {
			if id == "" {
				return "without commits"
			}
			return "at " + id
		}
		return nil, false, fmt.Errorf("%w: it was joat %s %s, started on branch %s (%s); now HEAD names %s, and %s is %s; %s",
			ErrUnclear, rec.Command, textsafe.Quote(rec.Target), textsafe.Quote(rec.Branch), at(rec.Commit),
			textsafe.Quote(head), textsafe.Quote(rec.Branch), at(tip), acceptAdvice(repoDir))
	}
	return rec, false, nil
}

// acceptAdvice is the way out when the undo is impossible.
func acceptAdvice(repoDir string) string {
	return "deleting " + operation.Path(repoDir) + " accepts the files as they are now"
}

// unfinishedError says which command was interrupted and how to undo it.
func unfinishedError(rec *operation.Record) error {
	return fmt.Errorf("%w (joat %s %s): undo it with %s, then run your command again",
		ErrUnfinished, rec.Command, textsafe.Quote(rec.Target), rec.AbortCommand())
}

// CheckUnfinished returns ErrUnfinished if a command was interrupted. The record of a
// complete one is deleted; if that fails it is an error, because if HEAD or the
// branch later returns to where it was, the record would look unfinished. The caller must hold the operation lock (ADR 0029).
func CheckUnfinished(repoDir string) error {
	rec, complete, err := Unfinished(repoDir)
	switch {
	case err != nil:
		return err
	case rec == nil:
		return nil
	case complete:
		return operation.Remove(repoDir)
	}
	return unfinishedError(rec)
}

// AbortResult says what Abort did.
type AbortResult struct {
	Branch  string // the current branch, as before the command
	Commit  string // its commit, "" if it has none
	Target  string // the branch that was being switched to or merged
	Written int    // files given their old content back
	Removed int    // files deleted that only the new commit has
}

// undo is what the steps of Abort share.
type undo struct {
	repoDir, root string
	rec           *operation.Record
	from, to      map[string]string // the old and the new commit: path to blob ID
	changed       []string          // the paths that differ, sorted
	ignoresCase   bool
}

// Abort puts the working folder and the index back to the state before the interrupted
// command, which must be the given one (operation.Checkout or operation.Merge): a person who
// asks to undo a merge does not expect a checkout to be undone. It first checks everything, and changes nothing if a file holds something that
// neither commit has for it. It can be interrupted as well, and run again. Order (ADR 0036):
// temp files, folder names, new files, empty folders, old files, index, record.
func Abort(project, command string) (AbortResult, error) {
	var res AbortResult
	repoDir, err := repo.Check(project)
	if err != nil {
		return res, err
	}
	rec, complete, err := Unfinished(repoDir)
	if err != nil {
		return res, err
	}
	if rec == nil {
		// A merge that stopped on conflicts has a record of its own.
		if st, err := commit.ReadPendingMerge(repoDir); err != nil {
			return res, err
		} else if st != nil {
			return res, fmt.Errorf("%w: %w", ErrNothingToAbort, mergestate.ErrInProgress)
		}
		return res, ErrNothingToAbort
	}
	if complete {
		if err := operation.Remove(repoDir); err != nil {
			return res, err
		}
		return res, fmt.Errorf("%w: joat %s %s was complete", ErrNothingToAbort, rec.Command, textsafe.Quote(rec.Target))
	}
	if rec.Command != command {
		return res, unfinishedError(rec)
	}
	res.Branch, res.Commit, res.Target = rec.Branch, rec.Commit, rec.Target
	u := undo{repoDir: repoDir, rec: rec}
	if u.root, err = filepath.Abs(project); err != nil {
		return res, err
	}
	if u.ignoresCase, err = caseInsensitive(u.root); err != nil {
		return res, err
	}
	if u.from, err = filesOf(repoDir, rec.Commit); err != nil {
		return res, fmt.Errorf("nothing was undone; %s: commit %s: %w", acceptAdvice(repoDir), rec.Commit, err)
	}
	if u.to, err = filesOf(repoDir, rec.TargetCommit); err != nil {
		return res, fmt.Errorf("nothing was undone; %s: commit %s: %w", acceptAdvice(repoDir), rec.TargetCommit, err)
	}
	for p, id := range u.from {
		if u.to[p] != id {
			u.changed = append(u.changed, p)
		}
	}
	for p := range u.to {
		if _, both := u.from[p]; !both {
			u.changed = append(u.changed, p)
		}
	}
	slices.Sort(u.changed)

	if err := u.check(); err != nil {
		return res, err
	}
	if err := u.removeTempFiles(); err != nil {
		return res, err
	}
	if u.ignoresCase {
		var old []string
		for _, p := range u.changed {
			if _, ok := u.from[p]; ok {
				old = append(old, p)
			}
		}
		if _, err := respellFolders(u.root, old); err != nil {
			return res, err
		}
	}
	if res.Removed, err = u.removeNewFiles(); err != nil {
		return res, err
	}
	if err := u.removeEmptyFolders(); err != nil {
		return res, err
	}
	if res.Written, err = u.writeOldFiles(); err != nil {
		return res, err
	}
	ix := index.New()
	for p, id := range u.from {
		if err := ix.Set(index.Entry{Path: p, Mode: index.ModeFile, ID: id}); err != nil {
			return res, err
		}
	}
	BeforeChange()
	if err := ix.Write(repoDir); err != nil {
		return res, err
	}
	BeforeChange()
	return res, operation.Remove(repoDir)
}

// filesOf returns the files of a commit, or none for the ID "".
func filesOf(repoDir, id string) (map[string]string, error) {
	if id == "" {
		return nil, nil
	}
	c, err := commit.Read(repoDir, id)
	if err != nil {
		return nil, err
	}
	return tree.Flatten(repoDir, c.Tree)
}

func (u *undo) path(p string) string { return filepath.Join(u.root, filepath.FromSlash(p)) }

// check refuses if undoing would lose something that is not in the store, write through a
// link, or fail for a reason that can be seen now. A missing file is fine.
func (u *undo) check() error {
	disk := folders{}
	// What each file on disk may hold: the versions of every path that leads to it. Where case
	// is ignored, README and readme are one file. A path that both commits share counts too.
	versions := map[string][]string{} // path as the disk spells it -> blob IDs
	bad := map[string]bool{}
	var occupied []string // old files where there is a folder now
	for _, p := range u.changed {
		blocked, err := u.linkAbove(p)
		if err != nil {
			return fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
		}
		if blocked != "" {
			bad[blocked] = true
			continue
		}
		stored, found, err := disk.storedPath(u.root, p)
		if err != nil {
			return fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
		}
		if !found {
			continue
		}
		fi, err := os.Lstat(u.path(stored))
		if err != nil {
			return fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
		}
		switch {
		case fi.IsDir():
			if _, old := u.from[p]; old {
				occupied = append(occupied, stored)
			}
		case !fi.Mode().IsRegular():
			bad[stored] = true
		default:
			for _, name := range []string{p, stored} {
				for _, side := range []map[string]string{u.from, u.to} {
					if id, ok := side[name]; ok {
						versions[stored] = append(versions[stored], id)
					}
				}
			}
		}
	}
	goes := map[string]bool{} // files that removeNewFiles deletes
	intact := map[string]string{}
	for _, stored := range slices.Sorted(maps.Keys(versions)) {
		id, err := u.hash(stored)
		if err != nil {
			return err
		}
		if !slices.Contains(versions[stored], id) {
			bad[stored] = true
			continue
		}
		intact[stored] = id
		if _, old := u.from[stored]; !old {
			goes[stored] = true
		}
	}

	// A folder in the place of an old file must become empty: it may hold only files that go,
	// temp files of the interrupted command, and folders that the new commit has.
	newFolders := map[string]bool{}
	for _, p := range u.changed {
		if _, ok := u.to[p]; ok {
			for _, dir := range prefixes(p)[:strings.Count(p, "/")] { // not p itself: that is a file
				newFolders[u.key(dir)] = true
			}
		}
	}
	for _, dir := range occupied {
		err := filepath.WalkDir(u.path(dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(u.root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			switch {
			case d.IsDir() && newFolders[u.key(rel)], goes[rel], u.isTemp(d):
			default:
				bad[rel] = true
				if d.IsDir() {
					return filepath.SkipDir
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("check %s: %w", textsafe.Quote(dir), err)
		}
	}
	var write []string
	for _, p := range u.changed {
		id, old := u.from[p]
		if !old {
			continue
		}
		// A plain file above an old file has to go too.
		for _, above := range prefixes(p)[:strings.Count(p, "/")] {
			stored, found, err := disk.storedPath(u.root, above)
			if err != nil {
				return fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
			}
			if !found {
				break
			}
			if fi, err := os.Lstat(u.path(stored)); err != nil {
				return fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
			} else if !fi.IsDir() {
				if !goes[stored] {
					bad[stored] = true
				}
				break
			}
		}
		if intact[p] != id {
			write = append(write, p)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("%w (%s): nothing was undone; move them out of the project, then run %s again",
			ErrEdited, named(slices.Sorted(maps.Keys(bad))), u.rec.AbortCommand())
	}
	if err := checkReserved(write, "the commit before the interrupted command"); err != nil {
		return err
	}
	for _, p := range write {
		if _, err := store.ReadBlob(u.repoDir, u.from[p]); err != nil {
			return fmt.Errorf("nothing was undone, because the old version of %s cannot be read (see joat fsck); %s: %w", textsafe.Quote(p), acceptAdvice(u.repoDir), err)
		}
	}
	// The new version on disk goes as well, and may be the last copy.
	var lost []string
	var cause error
	for _, stored := range slices.Sorted(maps.Keys(intact)) {
		if intact[stored] == u.from[stored] {
			continue // stays
		}
		if _, err := store.ReadBlob(u.repoDir, intact[stored]); err != nil {
			lost, cause = append(lost, stored), err
		}
	}
	if len(lost) > 0 {
		return fmt.Errorf("%w (%s): the stored copy cannot be read; nothing was undone; move them out of the project, then run %s again: %w",
			ErrLastCopy, named(lost), u.rec.AbortCommand(), cause)
	}
	return nil
}

// key is p in the form under which the file system finds it.
func (u *undo) key(p string) string {
	if u.ignoresCase {
		return index.Fold(p)
	}
	return p
}

// linkAbove returns the first part of p, not counting p itself, that is neither a folder nor
// a plain file: a link or junction may lead out of the project. "" means there is none.
func (u *undo) linkAbove(p string) (string, error) {
	for _, above := range prefixes(p)[:strings.Count(p, "/")] {
		if CannotExist(above) {
			return "", nil
		}
		fi, err := os.Lstat(u.path(above))
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if fi.Mode().IsRegular() {
			return "", nil // nothing is below a file
		}
		if fi.Mode().Type() != fs.ModeDir {
			return above, nil
		}
	}
	return "", nil
}

// hash returns the blob ID of the file at p, or "" if it is larger than any stored file.
func (u *undo) hash(p string) (string, error) {
	fi, err := os.Lstat(u.path(p))
	if err == nil && fi.Size() > store.MaxBlobSize {
		return "", nil
	}
	content, err := os.ReadFile(u.path(p))
	if err != nil {
		return "", fmt.Errorf("check %s: %w", textsafe.Quote(p), err)
	}
	return store.HashBlob(content), nil
}

func (u *undo) isTemp(d fs.DirEntry) bool {
	return d.Type().IsRegular() && strings.HasPrefix(d.Name(), tempPrefix(u.rec.Token))
}

// removeTempFiles deletes the temp files of the interrupted command, and of an interrupted
// undo of it, from the folders in which either writes.
func (u *undo) removeTempFiles() error {
	seen := map[string]bool{}
	for _, p := range u.changed {
		dir := filepath.Dir(u.path(p))
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
			continue // not there, or a file: then there is nothing below it
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return fmt.Errorf("look for temp files: %w", err)
		}
		for _, e := range entries {
			if !u.isTemp(e) {
				continue
			}
			BeforeChange()
			if err := retry(func() error { return os.Remove(filepath.Join(dir, e.Name())) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("delete a temp file: %w", err)
			}
		}
	}
	return nil
}

// find looks at the disk again for a plain file at p, because the steps before may have
// changed how it is spelled.
func (u *undo) find(disk folders, p string) (stored string, found bool, err error) {
	stored, found, err = disk.storedPath(u.root, p)
	if err != nil || !found {
		return "", false, err
	}
	fi, err := os.Lstat(u.path(stored))
	if err != nil {
		return "", false, err
	}
	return stored, fi.Mode().IsRegular(), nil
}

// removeNewFiles deletes the files at changed paths whose spelling on disk is not a path of
// the old commit.
func (u *undo) removeNewFiles() (removed int, err error) {
	disk := folders{}
	for _, p := range u.changed {
		stored, found, err := u.find(disk, p)
		if err != nil {
			return removed, fmt.Errorf("remove %s: %w", textsafe.Quote(p), err)
		}
		if _, old := u.from[stored]; !found || old {
			continue
		}
		BeforeChange()
		path := u.path(stored)
		if err := retry(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return removed, fmt.Errorf("remove %s: %w", textsafe.Quote(stored), err)
		}
		removed++
	}
	return removed, nil
}

// removeEmptyFolders removes the folders on the new commit's paths that are empty, deepest
// first.
func (u *undo) removeEmptyFolders() error {
	dirs := map[string]bool{}
	for _, p := range u.changed {
		if _, ok := u.to[p]; ok {
			for _, dir := range prefixes(p)[:strings.Count(p, "/")] {
				dirs[dir] = true
			}
		}
	}
	sorted := slices.Sorted(maps.Keys(dirs)) // a folder sorts before what is in it
	for _, dir := range slices.Backward(sorted) {
		path := u.path(dir)
		if entries, err := os.ReadDir(path); err != nil || len(entries) > 0 { // also: not a folder
			continue
		}
		BeforeChange()
		if err := retry(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove the empty folder %s (is it open in another program?): %w", textsafe.Quote(dir), err)
		}
	}
	return nil
}

// writeOldFiles writes the old version of every changed path that does not have it.
func (u *undo) writeOldFiles() (written int, err error) {
	disk := folders{}
	for _, p := range u.changed {
		id, old := u.from[p]
		if !old {
			continue
		}
		stored, found, err := u.find(disk, p)
		if err != nil {
			return written, fmt.Errorf("write %s: %w", textsafe.Quote(p), err)
		}
		if found && stored == p {
			now, err := u.hash(p)
			if err != nil {
				return written, err
			}
			if now == id {
				continue
			}
		}
		if _, err := os.Lstat(filepath.Dir(u.path(p))); err != nil {
			clear(disk) // a folder is about to be made, which the listings do not have
		}
		if err := writeFile(u.repoDir, u.root, p, id, true, u.rec.Token); err != nil {
			return written, err
		}
		written++
	}
	return written, nil
}
