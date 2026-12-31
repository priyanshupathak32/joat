// Package repack moves every object into one pack (ADR 0038). It never throws an object away.
//
// One rule decides every deletion: a copy is deleted only after another copy, which stays, was
// read and found good in this run. So it can end at any point without losing anything; what is
// left are copies too many, which the next run removes.
package repack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/priyanshupathak32/joat/internal/operation"
	"github.com/priyanshupathak32/joat/internal/pack"
	"github.com/priyanshupathak32/joat/internal/store"
)

// ErrMisnamed means that an intact pack has the name of the new one. It may hold objects that
// are nowhere else, so it is not replaced.
var ErrMisnamed = errors.New("another pack has the name of the new one")

// ErrNotAPack means that something else has the name of the new pack, for example a link to a
// file elsewhere. Reading ignores it, so it cannot take the place of the pack.
var ErrNotAPack = errors.New("something that is not a pack file has the name of the new pack")

// Result is what Run did.
type Result struct {
	Pack         string // file name of the pack that now holds everything, or "" if there was nothing to do
	Objects      int    // in that pack
	Size         int64  // of that pack
	Freed        int64  // size of the files that were deleted
	Loose, Packs int    // how many loose files and old packs were deleted

	Unreadable []string // objects without a good copy, and why; nothing of them was deleted
	Kept       []string // files that could not be deleted, or must not be, and why
}

// BeforeChange is called before every change to the disk. Tests end the process here.
var BeforeChange = func() {}

// written is called with the path of the new pack before it is read back. Tests damage it here.
var written = func(path string) {}

const tmpPrefix = "tmp-"

// Run packs the repository at repoDir (the .joat folder). The caller holds the operation lock.
func Run(repoDir string) (Result, error) {
	var res Result
	dir := filepath.Join(repoDir, store.PacksDir)
	if err := removeTemp(dir); err != nil {
		return res, err
	}
	loose, _, err := store.Loose(repoDir)
	if err != nil {
		return res, err
	}
	old, err := store.Packs(repoDir)
	if err != nil {
		return res, err
	}
	if len(loose) == 0 && len(old) <= 1 {
		// One pack is all there can be, unless it has the older format, without deltas. One that
		// cannot be opened is a matter for fsck.
		if len(old) == 0 || !store.OldPack(repoDir, old[0]) {
			return res, nil
		}
	}
	list, err := store.List(repoDir)
	if err != nil {
		return res, err
	}
	if len(list.IDs) > pack.MaxObjects {
		return res, fmt.Errorf("the repository has %d objects, and a pack can hold %d", len(list.IDs), pack.MaxObjects)
	}
	if err := makeFolder(repoDir, dir); err != nil {
		return res, err
	}

	tmp, sum, err := write(repoDir, dir, order(repoDir, list.IDs), &res)
	if err != nil {
		return res, fmt.Errorf("write the new pack: %w", err)
	}
	if tmp == "" { // no object could be read, so nothing may go
		for _, name := range old {
			if why := mustStay(repoDir, name, nil); why != "" {
				res.Kept = append(res.Kept, store.PacksDir+"/"+name+": "+why)
			}
		}
		return res, nil
	}
	written(tmp)
	info, err := install(repoDir, dir, tmp, sum)
	if err != nil {
		os.Remove(tmp) // if it is still there
		return res, err
	}
	// The last question before anything is deleted: do readers see this pack? On a disk that
	// ignores letter case, for example, the file that is there may be spelled differently.
	now, err := store.Packs(repoDir)
	if err != nil {
		return res, err
	}
	if !slices.Contains(now, store.PackName(sum)) {
		return res, fmt.Errorf("%w: %s/%s; move it away or give it exactly this name", ErrNotAPack, store.PacksDir, store.PackName(sum))
	}
	res.Pack, res.Objects, res.Size = store.PackName(sum), len(info.IDs), info.Size

	// These were read from the file that now has the final name.
	safe := make(map[string]bool, len(info.IDs))
	for _, id := range info.IDs {
		safe[id] = true
	}
	for _, id := range loose {
		if safe[id] {
			// The folder stays, also if it is empty: a writer may be about to use it.
			if res.remove(filepath.Join(repoDir, "objects", id[:2], id[2:]), "objects/"+id[:2]+"/"+id[2:]) {
				res.Loose++
			}
		}
	}
	for _, name := range old {
		if name == res.Pack {
			continue
		}
		if why := mustStay(repoDir, name, safe); why != "" {
			res.Kept = append(res.Kept, store.PacksDir+"/"+name+": "+why)
		} else if res.remove(filepath.Join(dir, name), store.PacksDir+"/"+name) {
			res.Packs++
		}
	}
	return res, nil
}

// removeTemp deletes what an interrupted run left.
func removeTemp(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tmpPrefix) && e.Type().IsRegular() {
			BeforeChange()
			if err := removeFile(filepath.Join(dir, e.Name())); err != nil {
				return fmt.Errorf("delete a leftover file: %w", err)
			}
		}
	}
	return nil
}

func makeFolder(repoDir, dir string) error {
	BeforeChange()
	err := os.Mkdir(dir, 0o755)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	// Also if it was there: the run that made it may have ended before this.
	return operation.SyncFolder(repoDir)
}

// write makes a temp file with every readable object and returns its path and checksum.
// Objects without a good copy go to res.Unreadable. If that is all of them, there is no file and
// path is empty.
func write(repoDir, dir string, ids []string, res *Result) (path, sum string, err error) {
	BeforeChange()
	f, err := os.CreateTemp(dir, tmpPrefix+"*")
	if err != nil {
		return "", "", err
	}
	name := f.Name() // not path: a return with an error sets that to "" first
	defer func() {
		if path == "" {
			f.Close() // an error here means only that it is closed already
			os.Remove(name)
		}
	}()
	w, err := pack.NewWriter(f)
	if err != nil {
		return "", "", err
	}
	added := 0
	for _, id := range ids {
		kind, body, err := store.Read(repoDir, id)
		if err != nil {
			res.Unreadable = append(res.Unreadable, err.Error())
			continue
		}
		if err := w.Add(id, kind, body); err != nil {
			return "", "", err
		}
		added++
	}
	if added == 0 {
		return "", "", nil
	}
	if sum, err = w.Close(); err != nil {
		return "", "", err
	}
	// Read-only, like every object: nothing changes a pack.
	if err := errors.Join(f.Chmod(0o444), f.Sync()); err != nil {
		return "", "", err
	}
	if err := f.Close(); err != nil {
		return "", "", err
	}
	return name, sum, nil
}

// install checks the temp file, gives it its final name, and returns what was read from the
// file that then has this name.
func install(repoDir, dir, tmp, sum string) (store.PackInfo, error) {
	info, err := store.CheckPack(repoDir, filepath.Base(tmp), true)
	if err != nil {
		return info, fmt.Errorf("read the new pack back: %w", err)
	}
	if info.Checksum != sum {
		return info, errors.New("read the new pack back: it is not what was written")
	}
	name := store.PackName(sum)
	final := filepath.Join(dir, name)
	fi, err := os.Lstat(final)
	if err == nil {
		if !fi.Mode().IsRegular() {
			return info, fmt.Errorf("%w: %s/%s; move it away", ErrNotAPack, store.PacksDir, name)
		}
		// The same objects were packed before. The file should be the same, but its disk may have
		// failed since, so it is not trusted before it was read.
		there, err := store.CheckPack(repoDir, name, true)
		switch {
		case err == nil && there.Checksum == sum:
			BeforeChange()
			if err := removeFile(tmp); err != nil {
				return there, err
			}
			return there, operation.SyncFolder(dir) // its own run may have ended before this
		case there.Checksum != "" && there.Checksum != sum:
			return there, fmt.Errorf("%w: %s/%s has the checksum %s; rename it to %s", ErrMisnamed, store.PacksDir, name, there.Checksum, store.PackName(there.Checksum))
		case !errors.Is(err, store.ErrCorrupt):
			return there, err // it cannot be read now; that does not make it damaged
		}
		BeforeChange()
		if err := os.Chmod(final, 0o644); err != nil { // Windows does not replace a read-only file
			return there, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return info, err
	}
	BeforeChange()
	if err := operation.Retry(func() error { return os.Rename(tmp, final) }); err != nil {
		return info, err
	}
	return info, operation.SyncFolder(dir)
}

// mustStay says why an old pack must not be deleted, or "" if it may go.
func mustStay(repoDir, name string, safe map[string]bool) string {
	unsafe := func(ids []string) int {
		return len(slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return safe[id] }))
	}
	info, err := store.CheckPack(repoDir, name, false)
	if err != nil && !errors.Is(err, store.ErrCorrupt) {
		return fmt.Sprintf("it cannot be checked now: %v", err)
	}
	if err != nil {
		// Its list may be damaged too, so this never deletes it. But the person must have a way
		// out, and needs to know what is at stake.
		ids, lerr := store.PackIDs(repoDir, name)
		if lerr != nil || len(ids) == 0 { // zeros at the end of the file look like an empty list
			return fmt.Sprintf("it is damaged, and so is its list of objects: %v", err)
		}
		if n := unsafe(ids); n > 0 {
			return fmt.Sprintf("it is damaged, and %d of the %d objects in its list have no good copy in a new pack: %v", n, len(ids), err)
		}
		return fmt.Sprintf("it is damaged, but all %d objects in its list are in the new pack, so you can move it out of .joat (keep it for a while: a damaged list may be wrong): %v", len(ids), err)
	}
	if n := unsafe(info.IDs); n > 0 {
		return fmt.Sprintf("it holds %d objects that are not in the new pack", n)
	}
	return ""
}

func removeFile(path string) error {
	err := operation.Retry(func() error { return os.Remove(path) })
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// remove deletes a file of which a good copy exists elsewhere. A failure is not an error of the
// whole run: the copy too many is harmless, and the next run tries again.
func (r *Result) remove(path, name string) bool {
	size := int64(0)
	if fi, err := os.Lstat(path); err == nil {
		size = fi.Size()
	}
	BeforeChange()
	if err := removeFile(path); err != nil {
		r.Kept = append(r.Kept, fmt.Sprintf("%s: %v", name, err))
		return false
	}
	r.Freed += size
	return true
}
