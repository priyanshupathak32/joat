package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	entries, err := os.ReadDir(filepath.Join(repo, PacksDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries { // sorted by ReadDir
		sum, ok := strings.CutPrefix(e.Name(), "pack-")
		sum, ok2 := strings.CutSuffix(sum, ".pack")
		if ok && ok2 && ValidID(sum) && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// withPack opens the pack called name for the time of f. An error says which pack it is about.
func withPack(repo, name string, f func(*pack.Pack) error) error {
	file, err := os.Open(filepath.Join(repo, PacksDir, name))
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

// readPacked reads an object from one pack and verifies it like a loose one. limit gives the
// largest size for a kind.
func readPacked(p *pack.Pack, id string, limit func(kind string) int64) (kind string, body []byte, err error) {
	e, found, err := p.Find(id)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", id, err)
	}
	if !found {
		return "", nil, errAbsent
	}
	if err := checkSize(e.Kind, e.Size, limit(e.Kind)); err != nil {
		return "", nil, fmt.Errorf("%s: %w", id, err)
	}
	if body, err = p.Read(e); err != nil {
		return "", nil, fmt.Errorf("%s: %w", id, err)
	}
	if hashParts([]byte(e.Kind+" "+strconv.Itoa(len(body))+"\x00"), body) != id {
		return "", nil, fmt.Errorf("%w: %s: hash mismatch", ErrCorrupt, id)
	}
	return e.Kind, body, nil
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
		var first error
		note := func(err error) {
			if first == nil && !errors.Is(err, errAbsent) {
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
		names, err := Packs(repo)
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
		if len(names) > 0 || first != nil { // without any pack there was nothing to miss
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
		if first == nil {
			return fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return first
	}
	return fmt.Errorf("%w (looking for %s)", ErrPacksChanging, id)
}

// packedIDs returns the IDs in all packs, and what is wrong with packs that cannot be listed.
func packedIDs(repo string) (ids []string, problems []error, err error) {
	for range lookups {
		names, err := Packs(repo)
		if err != nil {
			return nil, nil, err
		}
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
