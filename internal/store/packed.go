package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/priyanshupathak32/joat/internal/pack"
)

// An object can be stored in several places: as a file of its own ("loose") and in any number
// of packs (ADR 0038). This file finds the copies.

// PacksDir is the folder of the packs inside the repository.
const PacksDir = "packs"

// ErrPacksChanging is returned if a lookup had to start again too often because packs came
// and went. It never means that the object is missing.
var ErrPacksChanging = errors.New("the packs keep changing; try again")

// PackName returns the file name of the pack with this checksum.
func PackName(checksum string) string { return "pack-" + checksum + ".pack" }

// Packs returns the names of the pack files, sorted. Only regular files count: a broken link
// would be listed for ever and never be there. No folder means no packs.
func Packs(repo string) ([]string, error) {
	names, _, err := listPacks(repo)
	return names, err
}

// listPacks is Packs, and says whether the folder exists.
func listPacks(repo string) (names []string, exists bool, err error) {
	entries, err := os.ReadDir(filepath.Join(repo, PacksDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	for _, e := range entries { // sorted by ReadDir
		sum, ok := strings.CutPrefix(e.Name(), "pack-")
		sum, ok2 := strings.CutSuffix(sum, ".pack")
		if ok && ok2 && ValidID(sum) && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	return names, true, nil
}

// withPack opens the pack called name for the time of f. An error says which pack it is about.
func withPack(repo, name string, f func(*pack.Pack) error) error {
	file, err := os.Open(filepath.Join(repo, PacksDir, name))
	// Windows says "access denied" for a file that is about to be deleted, as long as another
	// program has it open. Soon it is gone.
	for try := 1; runtime.GOOS == "windows" && errors.Is(err, os.ErrPermission) && try < 4; try++ {
		time.Sleep(10 * time.Millisecond)
		file, err = os.Open(filepath.Join(repo, PacksDir, name))
	}
	if err != nil {
		return err // it has the path already
	}
	defer file.Close()
	fi, err := file.Stat()
	if err == nil {
		var p *pack.Pack
		if p, err = pack.Open(file, fi.Size()); err == nil {
			err = f(p)
		}
	}
	if err != nil {
		if errors.Is(err, pack.ErrCorrupt) {
			err = fmt.Errorf("%w: %w", ErrCorrupt, err)
		}
		return fmt.Errorf("%s/%s: %w", PacksDir, name, err)
	}
	return nil
}

// errAbsent says that one place does not have the object. It does not leave this package.
var errAbsent = errors.New("not here")

// overLimit marks an object that is larger than its reader wants, but not than its kind may
// be. If no copy can be read, that answer comes before any damage of another copy. It is not
// final at once, because the size may itself be damaged.
type overLimit struct{ error }

func (e overLimit) Unwrap() error { return e.error }

// checkSizes compares the declared size of an object with the limit of its kind and with the
// limit of the reader.
func checkSizes(id, kind string, size int64, limit func(kind string) int64) error {
	if err := checkSize(kind, size, maxSize(kind)); err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	if err := checkSize(kind, size, limit(kind)); err != nil {
		return overLimit{fmt.Errorf("%s: %w", id, err)}
	}
	return nil
}

// readPacked reads an object from one pack and verifies it like a loose one. limit gives the
// largest size for a kind that the caller wants.
func readPacked(p *pack.Pack, id string, limit func(kind string) int64) (kind string, body []byte, err error) {
	e, found, err := p.Find(id)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", id, err)
	}
	if !found {
		return "", nil, errAbsent
	}
	return readEntry(p, id, e, limit)
}

func readEntry(p *pack.Pack, id string, e pack.Entry, limit func(kind string) int64) (kind string, body []byte, err error) {
	if err := checkSizes(id, e.Kind, e.Size, limit); err != nil {
		return "", nil, err
	}
	if body, err = p.Read(e); err != nil {
		return "", nil, fmt.Errorf("%s: %w", id, err)
	}
	if err := checkHash(id, e.Kind, body); err != nil {
		return "", nil, err
	}
	return e.Kind, body, nil
}

func checkHash(id, kind string, body []byte) error {
	if hashParts([]byte(kind+" "+strconv.Itoa(len(body))+"\x00"), body) != id {
		return fmt.Errorf("%w: %s: hash mismatch", ErrCorrupt, id)
	}
	return nil
}

// hashParts is the ID of header and body without joining them in memory.
func hashParts(header, body []byte) string {
	h := sha256.New()
	h.Write(header) // a hash never returns a write error
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// looseError marks a failed read for which a loose file exists.
type looseError struct{ error }

func (e looseError) Unwrap() error { return e.error }

// LooseDamaged reports whether err, from reading an object, involves a loose file of it. Only
// then is there a file that a person can delete to make "joat add" write a new one. A damaged
// copy in a pack must stay: the pack holds other objects too, and "joat add" writes a loose
// copy beside it anyway.
func LooseDamaged(err error) bool {
	var l looseError
	return errors.As(err, &l)
}

const lookups = 10 // how often one lookup may start again

// These are called when a lookup has listed the packs, and before it lists them again. Tests
// change the packs here.
var afterListing, beforeSecondListing = func() {}, func() {}

// fromCopies tries the copies of object id until one is good: first loose, then packed for
// each pack. Both return errAbsent if they do not have it. If no copy is good, the first error
// is returned, or ErrNotFound if there is no copy.
//
// Another process may move objects into a pack meanwhile ("joat repack"). It makes the new
// pack before it removes anything, so looking for the loose file first cannot miss an object.
// A pack can still go away between the listing and the opening, and a listing that is made
// while files come and go may be incomplete. So before a bad answer the packs are listed again,
// and if anything changed, everything starts again.
func fromCopies(repo, id string, loose func() error, packed func(*pack.Pack) error) error {
	for try := range lookups {
		if try > 0 {
			time.Sleep(10 * time.Millisecond)
		}
		var first, tooLarge error
		note := func(err error) {
			var over overLimit
			if errors.As(err, &over) {
				tooLarge = over.error
			} else if first == nil && !errors.Is(err, errAbsent) {
				first = err
			}
		}
		err := loose()
		if err == nil {
			return nil
		}
		if !errors.Is(err, errAbsent) {
			note(looseError{err})
		}
		names, exists, err := listPacks(repo)
		if err != nil {
			note(err)
		}
		afterListing()
		changed := false
		for _, name := range names {
			err := withPack(repo, name, packed)
			if err == nil {
				return nil
			}
			if errors.Is(err, os.ErrNotExist) {
				changed = true
				continue
			}
			note(err)
		}
		if exists { // without the folder there never was a pack to miss
			beforeSecondListing()
			again, err := Packs(repo)
			if err != nil {
				note(err)
			}
			changed = changed || !slices.Equal(names, again)
		}
		if changed {
			continue
		}
		if tooLarge != nil {
			return tooLarge
		}
		if first == nil {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		if !LooseDamaged(first) && !strings.Contains(first.Error(), id) { // about a whole pack
			return fmt.Errorf("%s: not found elsewhere, and a pack cannot be searched: %w", id, first)
		}
		return first
	}
	return fmt.Errorf("%w (looking for %s)", ErrPacksChanging, id)
}

// Read returns kind and body of an object whose kind the caller does not know, verified like
// ReadObject.
func Read(repo, id string) (kind string, body []byte, err error) {
	if !ValidID(id) {
		return "", nil, fmt.Errorf("invalid object id %q", id)
	}
	err = fromCopies(repo, id, func() (err error) {
		kind, body, err = readLoose(repo, id, maxSize)
		return err
	}, func(p *pack.Pack) (err error) {
		kind, body, err = readPacked(p, id, maxSize)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return kind, body, nil
}

// PackInfo is what CheckPack found. IDs and Checksum are only set if the frame of the pack is
// right, so they can be trusted even if an object in it is damaged.
type PackInfo struct {
	IDs      []string
	Checksum string
	Size     int64
}

// CheckPack checks one file in the packs folder completely: the frame, and with objects set
// every object in it. It does not compare the checksum with the name.
func CheckPack(repo, name string, objects bool) (info PackInfo, err error) {
	err = withPack(repo, name, func(p *pack.Pack) error {
		sum, err := p.Verify()
		if err != nil {
			return err
		}
		ids, err := p.IDs()
		if err != nil {
			return err
		}
		info = PackInfo{ids, sum, p.Size()}
		if !objects {
			return nil
		}
		return walk(p, func(_ string, _ pack.Entry, err error) error { return err })
	})
	return info, err
}

// walk reads and verifies every object of a pack and calls f with the ID and kind of each, or
// with what is wrong with it. It ends if f returns an error.
func walk(p *pack.Pack, f func(id string, e pack.Entry, err error) error) error {
	return p.Walk(func(id string, e pack.Entry) error {
		return checkSizes(id, e.Kind, e.Size, maxSize)
	}, func(id string, e pack.Entry, body []byte, err error) error {
		if err != nil && !strings.Contains(err.Error(), id) {
			err = fmt.Errorf("%s: %w", id, err)
		} else if err == nil {
			err = checkHash(id, e.Kind, body)
		}
		return f(id, e, err)
	})
}

// WalkPack checks the copy of every object in one pack, whether or not there are other copies,
// and calls f for each; pos is for ReadCopy. It works also if the pack does not pass CheckPack.
// An error is about the whole pack: then f was not called for all objects. ErrTooMuchWork means
// that the pack was made to waste time.
func WalkPack(repo, name string, f func(id, kind string, pos int64, err error)) error {
	return withPack(repo, name, func(p *pack.Pack) error {
		return walk(p, func(id string, e pack.Entry, err error) error {
			f(id, e.Kind, e.Pos, err)
			return nil
		})
	})
}

// ErrTooMuchWork is what WalkPack returns for a pack whose objects unfold to far too much.
var ErrTooMuchWork = pack.ErrWork

// ReadCopy is Read for one copy: the loose one if name is "", else the one at pos in the pack
// called name. It does not search the pack, because a broken index can have an ID twice.
func ReadCopy(repo, name string, pos int64, id string) (kind string, body []byte, err error) {
	if name == "" {
		kind, body, err = readLoose(repo, id, maxSize)
	} else {
		err = withPack(repo, name, func(p *pack.Pack) (err error) {
			e, err := p.At(pos)
			if err == nil {
				kind, body, err = readEntry(p, id, e, maxSize)
			}
			return err
		})
	}
	if errors.Is(err, errAbsent) {
		err = fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return kind, body, err
}

// CheckLoose verifies the loose copy of an object and returns its kind. Without one the error
// wraps ErrNotFound.
func CheckLoose(repo, id string) (kind string, err error) {
	kind, _, err = ReadCopy(repo, "", 0, id)
	return kind, err
}

// OldPack reports whether a pack can be opened and has an older format than new ones.
func OldPack(repo, name string) (old bool) {
	err := withPack(repo, name, func(p *pack.Pack) error {
		old = p.Old()
		return nil
	})
	return err == nil && old
}

// PackIDs returns what the index of one pack lists, without checking the pack. If the pack is
// damaged, the list may be wrong.
func PackIDs(repo, name string) (ids []string, err error) {
	err = withPack(repo, name, func(p *pack.Pack) (err error) {
		ids, err = p.IDs()
		return err
	})
	return ids, err
}

// packedIDs returns the IDs in all packs, and what is wrong with packs that cannot be listed.
func packedIDs(repo string) (ids []string, problems []error, err error) {
	for range lookups {
		names, err := Packs(repo)
		if err != nil {
			return nil, nil, err
		}
		afterListing()
		ids, problems = nil, nil
		gone := false
		for _, name := range names {
			err := withPack(repo, name, func(p *pack.Pack) error {
				got, err := p.IDs()
				ids = append(ids, got...)
				return err
			})
			if errors.Is(err, os.ErrNotExist) {
				gone = true
			} else if err != nil {
				problems = append(problems, err)
			}
		}
		again, err := Packs(repo)
		if err != nil {
			return nil, nil, err
		}
		if !gone && slices.Equal(names, again) {
			return ids, problems, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, nil, ErrPacksChanging
}
