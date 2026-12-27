package access

import (
	"errors"
	"os"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

type highWater struct {
	HighWater time.Time `json:"high_water"`
}

func later(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

// time never runs backwards for a study: a license that was seen to expire stays
// expired after the system clock was set back. What was seen is written down once
// for each second. A study without a log has nothing that could expire.
func (s *Store) time(study refs.Study, lines []Entry) (time.Time, error) {
	now := s.clock()
	if len(lines) == 0 {
		return now, nil
	}
	now = later(now, lines[len(lines)-1].At)
	seen, e := s.seen(study)
	if e != nil {
		return now, e
	}
	if !due(lines, seen, now) {
		return later(now, seen), nil
	}
	l, e := fs.Lock(s.Work, home(study, "clock.lock"))
	if e != nil {
		return now, e
	}
	defer fs.Unlock(l)
	if seen, e = s.seen(study); e != nil || !seen.Before(now) {
		return seen, e
	}
	return now, s.save(s.Work, home(study, "clock.json"), highWater{now})
}

func (s *Store) seen(study refs.Study) (time.Time, error) {
	var x highWater
	e := load(s.Work, home(study, "clock.json"), &x)
	if e == nil && x.HighWater.IsZero() || errors.Is(e, os.ErrNotExist) {
		e = refs.ErrDamaged // it is written before the first line
	}
	return x.HighWater, e
}

// passed says whether a date has come, by the clock or by what was seen before.
func (s *Store) passed(study refs.Study, at time.Time) (bool, error) {
	if at.IsZero() || !s.clock().Before(at) {
		return !at.IsZero(), nil
	}
	seen, e := s.seen(study)
	return !seen.Before(at), e
}

func due(lines []Entry, seen, now time.Time) bool {
	if now.Unix() > seen.Unix() {
		return true
	}
	for _, x := range lines {
		if x.ExpiresAt != nil && seen.Before(*x.ExpiresAt) && !now.Before(*x.ExpiresAt) {
			return true
		}
	}
	return false
}
