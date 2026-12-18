package commit

import (
	"fmt"
	"time"
)

// Walk visits the commit with ID start, then its first parent, then that commit's first
// parent, and so on until a commit with no parent (ADR 0015). It calls visit(id, commit)
// for each one, newest first, and stops early when visit returns an error (which Walk
// returns unchanged) or after limit commits (limit <= 0 means no limit).
//
// Each commit is read through Read, so an ID that is not a commit is an error. If a parent
// cannot be read, the commits before it have already been visited and Walk returns an
// error naming the child and the parent it could not read. Only the first parent is
// followed; a commit with more parents is still visited and shows them in c.Parents.
//
// There is no check for loops: an ID is the hash of the content, including the parent's
// ID, so a commit cannot be its own ancestor. Walk only reads; it takes no locks.
func Walk(repoDir, start string, limit int, visit func(id string, c Commit) error) error {
	id, child := start, ""
	for n := 0; limit <= 0 || n < limit; n++ {
		c, err := Read(repoDir, id)
		if err != nil {
			if child != "" {
				return fmt.Errorf("history is damaged: the parent of commit %s: %w", child, err)
			}
			return err
		}
		if err := visit(id, c); err != nil {
			return err
		}
		if len(c.Parents) == 0 {
			return nil
		}
		id, child = c.Parents[0], id
	}
	return nil
}

// When returns the commit time in the zone stored in the commit (the writer's own offset),
// so the same commit prints the same text on every machine. A zone that does not parse
// (Decode never lets one through) is shown as UTC.
func (c Commit) When() time.Time {
	t := time.Unix(c.Time, 0).UTC()
	if len(c.Zone) != 5 || (c.Zone[0] != '+' && c.Zone[0] != '-') {
		return t
	}
	var h, m int
	if _, err := fmt.Sscanf(c.Zone[1:], "%02d%02d", &h, &m); err != nil {
		return t
	}
	offset := h*3600 + m*60
	if c.Zone[0] == '-' {
		offset = -offset
	}
	return t.In(time.FixedZone("", offset))
}
