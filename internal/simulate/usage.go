package simulate

import (
	"errors"
	"maps"
	"math"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// use is one line of the account of a plan. A start is written before anything
// runs and names the job that has to be cleared if no end follows. An end is
// settled when the replicate was stored. A stop tells how a version ended, with
// all that was used and stored until then. Seal is the digest of the rest, as for
// a replicate.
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
	Stops       map[string]ending `json:"stops,omitempty"`
	Seal        string            `json:"seal"`
}

func (u use) sealed() string {
	u.Seal = ""
	return fs.Digest(u)
}

// ending tells how a stream stopped and which replicates it had by then.
type ending struct {
	Stop   string `json:"stop"`
	Reps   int    `json:"reps"`
	SHA256 string `json:"sha256"`
}

// digests sums up replicates by their seals, in their order.
func digests(reps map[int]Rep) string {
	var all strings.Builder
	for _, rep := range slices.Sorted(maps.Keys(reps)) {
		all.WriteString(reps[rep].Seal + "\n")
	}
	return fs.Hash([]byte(all.String()))
}

const (
	maxUse = 1 << 20
	spare  = 4 * maxUse // of the account, for what a crash adds
	maxMS  = 2 * 366 * 24 * 60 * 60 * 1000
)

// maxUsage is how long an account can be. A test lowers it, to fill one quickly.
var maxUsage int64 = 256 << 20

// total is what the versions with the same content have used. A replicate costs
// its price once, however often it was started. Time counts each time.
type total struct {
	cost   int64
	ms     int64
	by     map[refs.Ref]int64 // the time of each version
	prices map[string]map[int]price
	stops  map[refs.Ref]map[string]ending
}

// price is what a stored replicate cost, and the version that ran it.
type price struct {
	micros int64
	source refs.Ref
}

type account struct {
	totals map[string]*total
	open   *use
}

func (a *account) of(binding string) *total {
	if a.totals[binding] == nil {
		a.totals[binding] = &total{by: map[refs.Ref]int64{}, prices: map[string]map[int]price{}, stops: map[refs.Ref]map[string]ending{}}
	}
	return a.totals[binding]
}

// enter is the only rule for the account, when it is read and when it is written.
func (a *account) enter(u use) error {
	t := a.of(u.Binding)
	if u.Event != "end" && a.open != nil || u.PriceMicros < 0 || u.LimitMS < 0 || u.MS < 0 || u.MS > maxMS {
		return refs.ErrDamaged
	}
	// The stop of a version is its last word.
	if u.Event != "end" && t.stops[u.Source] != nil {
		return refs.ErrDamaged
	}
	switch u.Event {
	case "start":
		if _, twice := t.prices[u.Stream][u.Rep]; twice || !fs.ID(u.Job) || u.Rep < 1 || u.Rep > most {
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
				t.prices[u.Stream] = map[int]price{}
			}
			t.prices[u.Stream][u.Rep] = price{s.PriceMicros, s.Source}
		}
		a.open = nil
	case "stop":
		// Lines that were taken away since do not add up to this.
		if u.PriceMicros != t.cost || u.MS != t.ms {
			return refs.ErrDamaged
		}
		for key, e := range u.Stops {
			if len(t.prices[key]) != e.Reps {
				return refs.ErrDamaged
			}
		}
		t.stops[u.Source] = u.Stops
	default:
		return refs.ErrDamaged
	}
	return nil
}

func usageFile(study refs.Study, id string) string { return path.Join(home(study, id), "usage.jsonl") }

// account reads the account of a plan. Each line has to name a version of this
// plan as it is stored, and what that version contains.
func (s *Store) account(study refs.Study, id string) (*account, int64, error) {
	type content struct {
		binding string
		keys    []string
	}
	a, known := &account{totals: map[string]*total{}}, map[refs.Ref]content{}
	end, err := lines(s, usageFile(study, id), maxUse, maxUsage, func(u use) error {
		if u.Seal != u.sealed() {
			return refs.ErrDamaged
		}
		c, ok := known[u.Source]
		if !ok {
			p, binding, err := s.origin(study, id, u.Source)
			if err != nil {
				return err
			}
			c = content{binding, p.keys()}
			known[u.Source] = c
		}
		right := slices.Contains(c.keys, u.Stream)
		if u.Event == "stop" {
			right = len(u.Stops) == len(c.keys) && !slices.ContainsFunc(c.keys, func(key string) bool {
				return !one(u.Stops[key].Stop, stopPrecision, stopFixed, stopInvalid, stopReps, stopCost, stopMinutes)
			})
		}
		if !right || u.Binding != c.binding {
			return refs.ErrDamaged
		}
		return a.enter(u)
	})
	return a, end, err
}

// history is all that is stored about the content of a plan, up to one version.
type history struct {
	account *account
	end     int64 // of the account
	logs    map[string]map[int]Rep
	ends    map[string]int64
}

// history reads the account and the replicates and holds them to each other. It is
// the only way to either of them, for a result as well as for a run, and changes
// nothing. What later versions added is left out.
func (s *Store) history(x *setup) (h history, err error) {
	h.logs, h.ends = map[string]map[int]Rep{}, map[string]int64{}
	if h.account, h.end, err = s.account(x.ref.Study, x.ref.ID); err != nil {
		return h, err
	}
	used, open := h.account.of(x.binding), h.account.open
	for _, st := range x.streams {
		if h.logs[st.key], h.ends[st.key], err = s.reps(x, st); err != nil {
			return h, err
		}
		left := maps.Clone(h.logs[st.key])
		for rep, p := range used.prices[st.key] {
			if p.source.Version > x.ref.Version {
				continue
			}
			if left[rep].Source != p.source {
				return h, refs.ErrDamaged
			}
			delete(left, rep)
		}
		// A replicate may have been stored just before its process ended.
		if open != nil && open.Binding == x.binding && open.Stream == st.key && left[open.Rep].Source == open.Source {
			delete(left, open.Rep)
		}
		if len(left) > 0 {
			return h, refs.ErrDamaged
		}
	}
	for n := 1; n < x.ref.Version && err == nil; n++ {
		err = s.former(x, h, n)
	}
	return h, err
}

// until leaves out what versions after this one ran.
func (h history) until(version int) map[string]map[int]Rep {
	out := map[string]map[int]Rep{}
	for key, reps := range h.logs {
		out[key] = maps.Clone(reps)
		maps.DeleteFunc(out[key], func(_ int, r Rep) bool { return r.Source.Version > version })
	}
	return out
}

// former works out again how a version ended whose replicates this one uses, and
// what it published. One that was interrupted has no stop and no result.
func (s *Store) former(x *setup, h history, n int) error {
	o, err := s.version(x.ref.Study, x.ref.ID, n)
	if err != nil {
		return err
	}
	y := *x
	y.ref = o.Ref
	if y.plan, err = refs.Read[Plan](o); err != nil {
		return err
	}
	if binding, err := y.plan.binding(); err != nil || binding != x.binding {
		return err
	}
	done, err := s.finished(y.ref)
	published := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	used := h.account.of(x.binding)
	stops := used.stops[y.ref]
	if stops == nil {
		if published {
			return refs.ErrDamaged
		}
		return nil
	}
	if err = y.numbers(); err != nil {
		return err
	}
	r, err := y.conclude(h.until(n), used, halted(stops))
	if err == nil && published && resultRef(y.ref, fs.Digest(r)) != done.Ref {
		err = refs.ErrDamaged
	}
	return err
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

// fitting works out how long the account can become, in the worst case, and
// refuses what would not leave that much free. A version is saved only with room
// for runs that are interrupted, and one that starts may have used some of it.
func (x *setup) fitting(ref refs.Ref, end int64, used *total, free int64) error {
	ref.SHA256 = strings.Repeat("0", 64)
	u := use{Source: ref, Binding: x.binding, Rep: most, Seal: ref.SHA256}
	size := func(u use) int64 {
		b, _ := encode(u)
		return int64(len(b))
	}
	stops := map[string]ending{}
	for _, st := range x.streams {
		stops[st.key] = ending{stopPrecision, most, ref.SHA256} // the longest
		reps := min(most, x.plan.Caps.Reps)
		if st.scenario != nil && st.scenario.Expected.Mode != "estimates" {
			reps = min(fixed, reps)
		}
		start, stop := u, u
		start.Event, start.Stream, start.Job, start.At = "start", st.key, strings.Repeat("0", 200), time.Time{}.Add(1).Format(time.RFC3339Nano)
		start.PriceMicros, start.LimitMS = math.MaxInt64, maxMS
		stop.Event, stop.Stream, stop.MS, stop.Settled = "end", st.key, maxMS, true
		end += int64(max(0, reps-len(used.prices[st.key]))) * (size(start) + size(stop))
	}
	u.Event, u.Rep, u.Stops, u.PriceMicros, u.MS = "stop", 0, stops, math.MaxInt64, maxMS
	if last := size(u); last > maxUse || end+last+free > maxUsage {
		return invalid("caps.reps，模拟记录会超出可读取的大小，请减少情境数、机制与条件数、重复次数上限，或缩短名称")
	}
	return nil
}

func (w *work) note(u use) error {
	u.Source, u.Binding = w.ref, w.binding
	return w.enter(u)
}

func (w *work) enter(u use) error {
	u.Seal = u.sealed()
	if err := w.account.enter(u); err != nil {
		return err
	}
	return w.ledger.append(u)
}

// recover settles the replicate that an earlier process left open. Its job is
// cleared before anything is changed. Nobody saw how long it ran, so the time since
// its start counts, up to what its commands could take. Then says what is stored
// about the content that it belongs to.
func (w *work) recover(then history) error {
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
		_, stored := then.logs[u.Stream][u.Rep]
		if stored { // the line may not be safe yet, and must be before the account says so
			log, err := w.store.open(logFile(w.ref.Study, w.ref.ID, u.Binding, u.Stream), then.ends[u.Stream], maxLine, maxLog)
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
	return w.empty()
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
