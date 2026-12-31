// Package store is JoAT's content-addressed object store.
//
// The on-disk format is specified in docs/decisions/0005-blob-object-format.md
// (blobs), 0013-tree-object-format.md (trees) and 0014-commit-object-refs-and-head.md
// (commits):
//
//	id   = lowercase hex of sha256("<kind> <size>\0" + body)    kind is "blob", "tree" or "commit"
//	file = zlib(header + body), stored at <repo>/objects/<id[:2]>/<id[2:]>
//
// An object can also be in a pack, a file with many objects (0038-packs.md). Everything that
// reads looks for the loose file first and in the packs second; new objects are written loose.
package store

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/priyanshupathak32/joat/internal/pack"
)

// idLen is the length of an object ID: a SHA-256 digest as hex (32 bytes * 2).
const idLen = sha256.Size * 2

// The object kinds. The kind word is part of the hashed header, so a blob and a tree
// with identical bytes get different IDs.
const (
	KindBlob   = "blob"
	KindTree   = "tree"
	KindCommit = "commit"
)

func validKind(kind string) bool { return kind == KindBlob || kind == KindTree || kind == KindCommit }

// ErrNotFound is returned by ReadBlob and ReadObject when no object has the given ID.
var ErrNotFound = errors.New("object not found")

// ErrCorrupt is returned by ReadBlob and ReadObject when an object's bytes do not match its ID or header.
var ErrCorrupt = errors.New("object is corrupt")

// ErrWrongType is returned when an object exists and is intact but is not of the kind
// that was asked for (for example reading a tree with ReadBlob).
var ErrWrongType = errors.New("object has a different type")

// ErrTooLarge is returned when an object is, or says it is, larger than its kind may be.
var ErrTooLarge = errors.New("object is too large")

// MaxBlobSize is the largest file JoAT stores. Objects are held in memory as a whole, and a
// few megabytes of zlib data can expand to gigabytes, so reading needs a bound (ADR 0032).
const MaxBlobSize = 512 << 20

// maxSize returns the largest body an object of a (valid) kind may have. Writing and reading
// use the same limit, so nothing can be stored that cannot be read back.
func maxSize(kind string) int64 {
	switch kind {
	case KindBlob:
		return MaxBlobSize
	case KindTree:
		return 32 << 20 // some 300,000 files in one folder; decoded, a tree takes several times its size
	default:
		return 1 << 20 // a commit: its own rules keep it below 128 KiB
	}
}

func checkSize(kind string, size, limit int64) error {
	if size > limit {
		return fmt.Errorf("%w: a %s of %d bytes, the limit is %d", ErrTooLarge, kind, size, limit)
	}
	return nil
}

// encode returns the bytes that are hashed and (compressed) stored: the header
// "<kind> <size>\0" followed by the body.
func encode(kind string, body []byte) []byte {
	header := kind + " " + strconv.Itoa(len(body)) + "\x00"
	out := make([]byte, 0, len(header)+len(body))
	out = append(out, header...)
	out = append(out, body...)
	return out
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b) // [32]byte array, not a slice
	return hex.EncodeToString(sum[:])
}

// HashBlob returns the ID of content without touching the disk.
func HashBlob(content []byte) string {
	return hashBytes(encode(KindBlob, content))
}

// HashObject returns the ID of an object of the given kind without touching the disk.
func HashObject(kind string, body []byte) (string, error) {
	if !validKind(kind) {
		return "", fmt.Errorf("unknown object kind %q", kind)
	}
	return hashBytes(encode(kind, body)), nil
}

// KindOf returns the kind ("blob", "tree" or "commit") named in the header of the stored
// object with this ID. Of a loose object it decompresses only the first few bytes, so it does
// not verify the hash or the size; ReadObject does that. A packed object is read and verified
// completely, because its kind is one byte that nothing else protects. It returns ErrNotFound if
// there is no such object and ErrCorrupt if the header cannot be read.
func KindOf(repo, id string) (kind string, err error) {
	if !ValidID(id) {
		return "", fmt.Errorf("invalid object id %q", id)
	}
	err = fromCopies(repo, id, func() (err error) {
		kind, err = looseKind(repo, id)
		return err
	}, func(p *pack.Pack) (err error) {
		kind, _, err = readPacked(p, id, maxSize)
		return err
	})
	if err != nil {
		return "", err
	}
	return kind, nil
}

func looseKind(repo, id string) (string, error) {
	f, err := os.Open(objectPath(repo, id))
	if errors.Is(err, os.ErrNotExist) {
		return "", errAbsent
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	zr, err := zlib.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("%w: %s: %w", ErrCorrupt, id, err)
	}
	defer zr.Close()
	// "<kind> <size>\0" is at most 6 + 1 + 20 + 1 bytes. ReadFull returns what it got
	// with ErrUnexpectedEOF when the object is shorter than the buffer; that is fine.
	buf := make([]byte, 32)
	n, err := io.ReadFull(zr, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%w: %s: %w", ErrCorrupt, id, err)
	}
	header, _, ok := bytes.Cut(buf[:n], []byte{0})
	if !ok {
		return "", fmt.Errorf("%w: %s: no header terminator", ErrCorrupt, id)
	}
	kind, _, found := strings.Cut(string(header), " ")
	if !found || !validKind(kind) {
		return "", fmt.Errorf("%w: %s: bad header %q", ErrCorrupt, id, header)
	}
	return kind, nil
}

// Exists reports whether an object with this ID is stored, loose or in a pack. It does not
// decompress or verify it; ReadObject does that. An invalid ID is an error, not "absent", and so
// is a pack that cannot be searched if no other place has the object.
func Exists(repo, id string) (bool, error) {
	if !ValidID(id) {
		return false, fmt.Errorf("invalid object id %q", id)
	}
	err := fromCopies(repo, id, func() error {
		fi, err := os.Lstat(objectPath(repo, id))
		if errors.Is(err, os.ErrNotExist) || err == nil && !fi.Mode().IsRegular() { // also a link, see WriteObject
			return errAbsent
		}
		return err
	}, func(p *pack.Pack) error {
		_, found, err := p.Find(id)
		if err == nil && !found {
			return errAbsent
		}
		return err
	})
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// packedGood reports whether a pack has a copy of the object that can be read.
func packedGood(repo, id string) bool {
	return fromCopies(repo, id, func() error { return errAbsent }, func(p *pack.Pack) error {
		_, _, err := readPacked(p, id, maxSize)
		return err
	}) == nil
}

// ValidID reports whether id is a well-formed object ID. ReadObject and Exists check this
// before building a path, so an ID such as "../../x" can never escape objects/.
func ValidID(id string) bool {
	if len(id) != idLen {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// objectPath returns where the object with the given (valid) ID lives.
func objectPath(repo, id string) string {
	return filepath.Join(repo, "objects", id[:2], id[2:])
}

// WriteBlob stores content in the repository at repo (the .joat directory) and
// returns its ID. Writing content that is already stored does nothing (see WriteObject).
func WriteBlob(repo string, content []byte) (string, error) {
	return WriteObject(repo, KindBlob, content)
}

// WriteObject stores body as an object of the given kind and returns its ID. Writing an
// object that is already stored does nothing; a copy in a pack counts only if it can be read, so
// writing an object again repairs one that is damaged there. A body over the limit of its kind is refused
// (ErrTooLarge). It does not validate the body: for trees
// and commits use package tree (Write, Build) and package commit (Write), which do;
// calling this with KindTree or KindCommit directly bypasses the format checks and is
// meant for tests.
func WriteObject(repo, kind string, body []byte) (string, error) {
	if !validKind(kind) {
		return "", fmt.Errorf("unknown object kind %q", kind)
	}
	if err := checkSize(kind, int64(len(body)), maxSize(kind)); err != nil {
		return "", err
	}
	raw := encode(kind, body)
	id := hashBytes(raw)
	path := objectPath(repo, id)

	// Lstat: a link to an object of another repository does not count, and is replaced (ADR 0039).
	fi, err := os.Lstat(path)
	isLink := err == nil && fi.Mode()&os.ModeSymlink != 0
	if err == nil && !isLink || packedGood(repo, id) {
		return id, nil // same content, same ID: already stored
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil { // Close flushes; skipping it truncates the data
		return "", err
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// Write to a temp file in the same directory, then rename. Rename is atomic,
	// so a crash never leaves a half-written object at the final path.
	tmp, err := os.CreateTemp(dir, "tmp-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(buf.Bytes())
	// Sync forces the data to disk before the rename, so a power loss cannot
	// leave an empty or truncated object at the final path.
	serr := tmp.Sync()
	cerr := tmp.Close()
	if werr != nil || serr != nil || cerr != nil {
		os.Remove(tmpName)
		return "", fmt.Errorf("write object %s: %w", id, errors.Join(werr, serr, cerr))
	}
	// Objects are immutable: make them read-only like Git does.
	if err := os.Chmod(tmpName, 0o444); err != nil {
		os.Remove(tmpName)
		return "", fmt.Errorf("write object %s: %w", id, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		// On Windows the rename fails if a concurrent writer or reader holds the
		// target; the object being there is all we wanted. By now it may be in a pack.
		if fi, serr := os.Lstat(path); serr == nil && fi.Mode().IsRegular() || packedGood(repo, id) {
			return id, nil
		}
		return "", fmt.Errorf("write object %s: %w", id, err)
	}
	return id, nil
}

// ReadBlob returns the content of the blob with the given ID. It verifies the header,
// the size and the hash, and returns ErrCorrupt if any is wrong, or ErrWrongType if the
// object is intact but is not a blob.
func ReadBlob(repo, id string) ([]byte, error) {
	return ReadObject(repo, KindBlob, id)
}

// ReadBlobUpTo is ReadBlob for a caller that has no use for more than limit bytes. A larger
// blob is refused with ErrTooLarge after reading only its header.
func ReadBlobUpTo(repo, id string, limit int64) ([]byte, error) {
	return readObject(repo, KindBlob, id, min(limit, maxSize(KindBlob)))
}

// ReadObject returns the body of the object with the given ID, which must be of the given
// kind. It verifies the header, the size and the hash (ErrCorrupt), and the kind
// (ErrWrongType). Apart from a small read buffer it never
// decompresses more than the header declares, and it refuses an object
// that declares more than its kind may have (ErrTooLarge).
func ReadObject(repo, kind, id string) ([]byte, error) {
	if !validKind(kind) {
		return nil, fmt.Errorf("unknown object kind %q", kind)
	}
	return readObject(repo, kind, id, maxSize(kind))
}

// readObject is ReadObject with a limit for objects of the wanted kind. One of another kind
// is held to its own limit; it is read only to tell a wrong type from damage.
func readObject(repo, kind, id string, limit int64) (body []byte, err error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("invalid object id %q", id)
	}
	limits := func(k string) int64 {
		if k == kind {
			return limit
		}
		return maxSize(k)
	}
	got := ""
	err = fromCopies(repo, id, func() (err error) {
		got, body, err = readLoose(repo, id, limits)
		return err
	}, func(p *pack.Pack) (err error) {
		got, body, err = readPacked(p, id, limits)
		return err
	})
	if err != nil {
		return nil, err
	}
	if got != kind {
		return nil, fmt.Errorf("%w: %s is a %s, not a %s", ErrWrongType, id, got, kind)
	}
	return body, nil
}

// readLoose reads and verifies the loose copy of an object. limit gives the largest size for a
// kind.
func readLoose(repo, id string, limit func(kind string) int64) (kind string, body []byte, err error) {
	f, err := os.Open(objectPath(repo, id))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, errAbsent
	}
	if err != nil {
		return "", nil, err
	}
	defer f.Close()

	zr, err := zlib.NewReader(f)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %s: %w", ErrCorrupt, id, err)
	}
	defer zr.Close()
	// Nothing here is trusted yet: the header is read first, and it bounds the rest.
	br := bufio.NewReader(zr)
	kind, size, header, err := readHeader(br)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %s: %w", ErrCorrupt, id, err)
	}
	if err := checkSizes(id, kind, size, limit); err != nil {
		return "", nil, err
	}
	// One byte more than declared, to notice a longer body, and because zlib verifies its
	// checksum only when the end is read. ReadAll grows its buffer as data arrives, so a small
	// file that declares a large size does not cost memory.
	content, err := io.ReadAll(io.LimitReader(br, size+1))
	if err != nil {
		return "", nil, fmt.Errorf("%w: %s: %w", ErrCorrupt, id, err)
	}
	if int64(len(content)) != size {
		return "", nil, fmt.Errorf("%w: %s: the body does not have the declared %d bytes", ErrCorrupt, id, size)
	}
	if hashParts(header, content) != id {
		return "", nil, fmt.Errorf("%w: %s: hash mismatch", ErrCorrupt, id)
	}
	return kind, content, nil
}

// maxHeaderLen is more than the longest header, "commit", a space, 19 digits and a NUL.
const maxHeaderLen = 32

// readHeader reads "<kind> <size>\0" and returns its parts and its bytes, the NUL included.
func readHeader(r io.ByteReader) (kind string, size int64, header []byte, err error) {
	for {
		b, err := r.ReadByte()
		if errors.Is(err, io.EOF) || len(header) == maxHeaderLen {
			return "", 0, nil, errors.New("no header terminator")
		}
		if err != nil {
			return "", 0, nil, err
		}
		header = append(header, b)
		if b == 0 {
			break
		}
	}
	text := string(header[:len(header)-1])
	kind, sizeStr, found := strings.Cut(text, " ")
	size, convErr := strconv.ParseInt(sizeStr, 10, 64) // not Atoi: an int may have 32 bits
	// Require the canonical decimal form, so "blob 05" or "blob +5" cannot be a second ID for the same content.
	if !found || !validKind(kind) || convErr != nil || size < 0 || strconv.FormatInt(size, 10) != sizeStr {
		return "", 0, nil, fmt.Errorf("bad header %q", text)
	}
	return kind, size, header, nil
}

// Listing is what List found.
type Listing struct {
	IDs    []string // every stored object once, loose or packed, sorted
	Strays []string // what else is in the objects folder, relative to it, with slashes
	Packs  []error  // packs whose list of objects cannot be read
	Loose  []string // those of IDs that are files of their own, sorted
}

// List returns the IDs of every stored object, and everything in the objects folder that is not
// one: leftover temp files, files with a wrong name, folders where a file belongs. It reads names
// only, not contents; use ReadObject to verify an object. A missing objects folder is an empty
// store.
func List(repo string) (Listing, error) {
	// Loose objects first: one that moves into a pack meanwhile is then seen at least once.
	ids, strays, err := Loose(repo)
	if err != nil {
		return Listing{}, err
	}
	packed, problems, err := packedIDs(repo)
	if err != nil {
		return Listing{}, err
	}
	loose := ids
	if len(packed) > 0 {
		ids = slices.Concat(loose, packed)
		slices.Sort(ids)
		ids = slices.Compact(ids)
	}
	return Listing{ids, strays, problems, loose}, nil
}

// Loose lists the objects that are files of their own, and everything else in their folders.
func Loose(repo string) (ids, strays []string, err error) {
	top, err := os.ReadDir(filepath.Join(repo, "objects"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, d := range top { // ReadDir sorts by name, so the result is sorted
		if !d.IsDir() || len(d.Name()) != 2 || !ValidID(d.Name()+strings.Repeat("0", idLen-2)) {
			strays = append(strays, d.Name())
			continue
		}
		inner, err := os.ReadDir(filepath.Join(repo, "objects", d.Name()))
		if err != nil {
			return nil, nil, err
		}
		for _, f := range inner {
			id := d.Name() + f.Name()
			if f.Type().IsRegular() && ValidID(id) {
				ids = append(ids, id)
			} else {
				strays = append(strays, d.Name()+"/"+f.Name())
			}
		}
	}
	return ids, strays, nil
}
