package commit

import "time"

// Walk visits the commit with ID start and every commit reachable from it through any
// parent, each exactly once, children before parents (ADR 0022; this replaces the
// first-parent-only walk of ADR 0015). Among the commits that may come next the newest
// goes first, so on a straight line of history the order is the same as before. It calls
// visit(id, commit) for each one and stops early when visit returns an error (which Walk
// returns unchanged) or after limit commits (limit <= 0 means no limit).
//
// The whole history is read before the first visit, because the order cannot be known
// otherwise. So a damaged or missing ancestor is reported before anything is visited,
// with an error naming the child that pointed at it (a change from ADR 0015, which printed
// the newer commits first), and a history longer than maxGraphCommits is refused. Each
// commit is then read again as it is visited, so a commit that changed in between is
// reported as an error, not shown stale. Walk only reads; it takes no locks.
func Walk(repoDir, start string, limit int, visit func(id string, c Commit) error) error {
	g, err := LoadGraph(repoDir, start)
	if err != nil {
		return err
	}
	for _, id := range g.order(start, limit) {
		c, err := Read(repoDir, id)
		if err != nil {
			return err
		}
		if err := visit(id, c); err != nil {
			return err
		}
	}
	return nil
}

// When returns the commit time in the zone stored in the commit (the writer's own offset),
// so the same commit prints the same text on every machine. A zone that does not parse
// (Decode never lets one through) is shown as UTC.
func (c Commit) When() time.Time {
	t := time.Unix(c.Time, 0).UTC()
	if !validZone(c.Zone) {
		return t
	}
	h := int(c.Zone[1]-'0')*10 + int(c.Zone[2]-'0')
	m := int(c.Zone[3]-'0')*10 + int(c.Zone[4]-'0')
	offset := h*3600 + m*60
	if c.Zone[0] == '-' {
		offset = -offset
	}
	return t.In(time.FixedZone("", offset))
}
