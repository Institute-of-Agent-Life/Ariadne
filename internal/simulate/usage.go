package simulate

import (
	"errors"
	"maps"
	"math"
	"path"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// use is one line of the account of a plan. A start is written before anything
// runs and names the job that has to be cleared if no end follows. An end is
// settled when the replicate was stored. A stop tells how a version ended.
type use struct {
	Event       string            `json:"event"`
	Source      refs.Ref          `json:"source"`
	Binding     string            `json:"binding"`
	Job         string            `json:"job,omitempty"`
	Stream      string            `json:"stream,omitempty"`
	Rep         int               `json:"rep,omitempty"`
	At          string            `json:"at,omitempty"`
	PriceMicros int64             `json:"price_micros,omitempty"`
	LimitMS     int64             `json:"limit_ms,omitempty"`
	MS          int64             `json:"ms,omitempty"`
	Settled     bool              `json:"settled,omitempty"`
	Stops       map[string]string `json:"stops,omitempty"`
}

const (
	maxUse   = 1 << 20
	maxUsage = 256 << 20
	maxMS    = 2 * 366 * 24 * 60 * 60 * 1000
)

// total is what the versions with the same content have used. A replicate costs
// its price once, however often it was started. Time counts each time.
type total struct {
	cost   int64
	ms     int64
	by     map[refs.Ref]int64 // the time of each version
	prices map[string]map[int]int64
	stops  map[refs.Ref]map[string]string
}

type account struct {
	totals map[string]*total
	open   *use
}

func (a *account) of(binding string) *total {
	if a.totals[binding] == nil {
		a.totals[binding] = &total{by: map[refs.Ref]int64{}, prices: map[string]map[int]int64{}, stops: map[refs.Ref]map[string]string{}}
	}
	return a.totals[binding]
}

// enter is the only rule for the account, when it is read and when it is written.
func (a *account) enter(u use) error {
	t := a.of(u.Binding)
	if u.Event != "end" && a.open != nil || u.PriceMicros < 0 || u.LimitMS < 0 || u.MS < 0 || u.MS > maxMS {
		return refs.ErrDamaged
	}
	switch u.Event {
	case "start":
		if _, twice := t.prices[u.Stream][u.Rep]; twice || u.Job == "" || u.Rep < 1 || u.Rep > most {
			return refs.ErrDamaged
		}
		a.open = &u
	case "end":
		s := a.open
		if s == nil || s.Source != u.Source || s.Binding != u.Binding || s.Stream != u.Stream || s.Rep != u.Rep || t.ms > math.MaxInt64-u.MS {
			return refs.ErrDamaged
		}
		t.ms += u.MS
		t.by[u.Source] += u.MS
		if u.Settled {
			if t.cost > math.MaxInt64-s.PriceMicros {
				return refs.ErrDamaged
			}
			t.cost += s.PriceMicros
			if t.prices[u.Stream] == nil {
				t.prices[u.Stream] = map[int]int64{}
			}
			t.prices[u.Stream][u.Rep] = s.PriceMicros
		}
		a.open = nil
	case "stop":
		t.stops[u.Source] = u.Stops
	default:
		return refs.ErrDamaged
	}
	return nil
}

func usageFile(study refs.Study, id string) string { return path.Join(home(study, id), "usage.jsonl") }

func (s *Store) account(study refs.Study, id string) (*account, int64, error) {
	a := &account{totals: map[string]*total{}}
	end, err := lines(s.root(), usageFile(study, id), maxUse, maxUsage, a.enter)
	return a, end, err
}

// room refuses caps below what was used already. All of that counts, so a lower
// cap could only hide a part of it.
func (x *setup) room(t *total) error {
	c := x.plan.Caps
	for _, reps := range t.prices {
		for rep := range reps {
			if (rep+batch-1)/batch*batch > c.Reps {
				return invalid("caps.reps")
			}
		}
	}
	if c.CostMicros < t.cost {
		return invalid("caps.cost_micros")
	}
	// A version may itself run over a little until its last command has ended.
	if t.ms-t.by[x.ref] > int64(c.Minutes)*60_000 {
		return invalid("caps.minutes")
	}
	return nil
}

func (w *work) note(u use) error {
	u.Source, u.Binding = w.ref, w.binding
	return w.enter(u)
}

func (w *work) enter(u use) error {
	if err := w.account.enter(u); err != nil {
		return err
	}
	return w.ledger.append(u)
}

// recover settles the replicate that an earlier process left open. Its job is
// cleared before anything is deleted or read. Nobody saw how long it ran, so the
// time since its start counts, up to what its commands could take.
func (w *work) recover() error {
	if u := w.account.open; u != nil {
		if err := w.store.Jobs.Clear(u.Job); err != nil {
			return errors.Join(ErrRunning, err)
		}
		ms := u.LimitMS
		if at, err := time.Parse(time.RFC3339Nano, u.At); err == nil {
			if passed := time.Since(at).Milliseconds(); passed >= 0 {
				ms = min(ms, passed)
			}
		}
		stored := false
		name := logFile(w.ref.Study, w.ref.ID, u.Binding, u.Stream)
		end, err := lines(w.store.root(), name, maxLine, maxLog, func(r Rep) error {
			stored = stored || r.Rep == u.Rep && r.Source == u.Source
			return nil
		})
		if err != nil {
			return err
		}
		if stored { // the line may not be safe yet, and must be before the account says so
			log, err := w.store.open(name, end, maxLine, maxLog)
			if err != nil {
				return err
			}
			if err = errors.Join(log.flush(log.File), log.Close()); err != nil {
				return err
			}
		}
		if err := w.enter(use{Event: "end", Source: u.Source, Binding: u.Binding, Stream: u.Stream, Rep: u.Rep, MS: ms, Settled: stored}); err != nil {
			return err
		}
	}
	return w.store.root().RemoveAll(w.folder())
}

// limit is the longest that the commands of one replicate can take.
func (x *setup) limit(left int64) int64 {
	sum := int64(0)
	add := func(seconds int) { sum += min(int64(seconds), left/1000+1) * 1000 }
	for _, p := range x.manifest.EnvProbes {
		add(p.TimeoutSeconds)
	}
	for _, s := range x.manifest.Steps {
		add(s.TimeoutSeconds)
	}
	return min(sum, left)
}

// whole checks that the replicates and the account speak of the same ones.
func (w *work) whole() error {
	rows := 0
	for _, reps := range w.logs {
		rows += len(reps)
	}
	for key, prices := range w.account.of(w.binding).prices {
		if !maps.EqualFunc(prices, w.logs[key], func(int64, Rep) bool { return true }) {
			return refs.ErrDamaged
		}
		rows -= len(prices)
	}
	if rows != 0 {
		return refs.ErrDamaged
	}
	return nil
}
