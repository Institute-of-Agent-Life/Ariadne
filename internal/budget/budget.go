// Package budget accounts for commitments in the dispatch critical section.
// Amounts are integral units of the researcher's price table.
package budget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var ErrLimit = errors.New("超过额度上限")

// ErrUnsaid is about limits that were lost and not stated again. That is not the
// same as none.
var ErrUnsaid = fmt.Errorf("额度遗失过，还没有重新写明这个研究的上限: %w", jobs.ErrUnverified)

type Limits struct {
	Cost      int64 `json:"cost,omitempty"`
	Seconds   int64 `json:"seconds,omitempty"`
	Processes int   `json:"processes,omitempty"`
	Count     int   `json:"count,omitempty"`
}

// Config names a study by its directory name, as in "study@real", and a channel
// of it as "study@real/channel".
type Config struct {
	Schema   string            `json:"schema"`
	Version  int               `json:"version"`
	Studies  map[string]Limits `json:"studies"`
	Channels map[string]Limits `json:"channels"`
	Prices   map[string]int64  `json:"prices"`
	// Listed says that prices.json was kept when this was published.
	Listed bool `json:"listed,omitempty"`
	// Repaired says what was gone when the researcher published this.
	Repaired *jobs.Loss `json:"repaired,omitempty"`
	repaired bool       // this or an earlier version
}

// Unsaid reports that nobody has stated the limits of a study since some were lost.
func (c Config) Unsaid(study refs.Study) bool {
	_, said := c.Studies[study.Dir()]
	return c.repaired && !said
}

type Request struct {
	Study string `json:"study"`
	// Commitments from before this was written say nothing here.
	Synthetic jobs.StudyKind `json:"synthetic,omitzero"`
	Channel   string         `json:"channel"`
	Grant     string         `json:"grant"`
	Limits    Limits         `json:"limits"`
	Price     string         `json:"price"`
	Local     bool           `json:"local"`
	Seconds   int64          `json:"seconds"`
}

func (r Request) owner() refs.Study {
	return refs.Study{ID: r.Study, Synthetic: r.Synthetic == jobs.Synthetic}
}

// identify takes the kind that a request does not say from its task.
func (r *Request) identify(t jobs.Task) {
	if r.Synthetic == jobs.Unsaid && r.Study == t.Study {
		r.Synthetic = t.Synthetic
	}
}

type Summary struct {
	Consumed, Committed, Queued, Unknown, Seconds int64
	Processes, Count                              int
	Limits                                        Limits
}

func read(s *jobs.Store, name string, v any) error {
	b, e := s.Root.ReadFile("budget/" + name + ".json")
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}

// Current repairs the derived shortcut under the same lock as publishers.
func Current(s *jobs.Store) (c Config, err error) {
	err = s.Locked(func() error { var e error; c, e = currentLocked(s); return e })
	return
}

// Version reads one publication, which never changes.
func Version(s *jobs.Store, n int) (Config, error) {
	var c Config
	name := fmt.Sprintf("v%d", n)
	if e := read(s, name, &c); errors.Is(e, os.ErrNotExist) {
		return c, e
	} else if e != nil || c.Schema != "ariadne.budget/v1" || c.Version != n {
		return Config{}, fmt.Errorf("budget/%s.json: %w", name, jobs.ErrUnverified)
	}
	return c, nil
}

// Confirmed is the cost that the researcher accepted for a job, if there is one.
func Confirmed(s *jobs.Store, id string) (n int64, ok bool, e error) {
	if e = read(s, "confirmed/"+id, &n); errors.Is(e, os.ErrNotExist) {
		return 0, false, nil
	}
	return n, e == nil, e
}

func currentLocked(s *jobs.Store) (Config, error) {
	var c Config
	entries, e := fs.ReadDir(s.Root.FS(), "budget")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return c, e
	}
	highest := 0
	for _, f := range entries {
		n := f.Name()
		if !strings.HasPrefix(n, "v") || !strings.HasSuffix(n, ".json") {
			continue
		}
		i, e := strconv.Atoi(strings.TrimSuffix(n[1:], ".json"))
		if e != nil || i < 1 || n != fmt.Sprintf("v%d.json", i) {
			return c, fmt.Errorf("budget/%s: %w", n, jobs.ErrUnverified)
		}
		highest = max(highest, i)
	}
	// The shortcut is written after the version, so it can be one behind. Work from
	// before the versions said so can lack it.
	raw, err := s.Root.ReadFile("budget/prices.json")
	var last Config
	known := err == nil && json.Unmarshal(raw, &last) == nil && last.Schema != ""
	if !known {
		last = Config{}
	}
	uses, e := s.Uses()
	if e != nil {
		return c, e
	}
	gone := jobs.Loss{Of: "额度与价格", Dir: "budget", Last: max(highest, last.Version, uses.Limits)}
	listed, repaired := 0, false
	for i := 1; i <= gone.Last; i++ {
		v, e := Version(s, i)
		if errors.Is(e, os.ErrNotExist) || errors.Is(e, jobs.ErrUnverified) {
			gone.Missing = append(gone.Missing, i)
			continue
		} else if e != nil {
			return Config{}, e
		}
		if v.Repaired != nil {
			repaired = true
			gone.Missing = slices.DeleteFunc(gone.Missing, func(n int) bool { return slices.Contains(v.Repaired.Missing, n) })
		}
		if v.Listed {
			listed = i
		}
		c = v
	}
	// Republish leaves the loss in the shortcut until its version is there.
	begun := last.Repaired != nil && last.Version == last.Repaired.Last && highest <= last.Version
	if begun || !known && max(listed, uses.Limits) > 0 || last.Version < listed-1 {
		gone.List = "budget/prices.json"
	}
	var unmetered *jobs.Loss
	if _, e = metered(s, new(Metering)); errors.As(e, &unmetered) {
		gone.Exempt = unmetered.Exempt
	} else if e != nil {
		return Config{}, e
	}
	if gone.List+gone.Exempt != "" || len(gone.Missing) > 0 {
		return Config{}, &gone
	}
	if highest > 0 {
		want, _ := json.Marshal(c)
		if err != nil || !bytes.Equal(raw, want) {
			if e = s.SaveLocked("budget/prices.json", c); e != nil {
				return Config{}, e
			}
		}
	}
	c.repaired = repaired
	return c, nil
}

// Publish makes the next version of the limits and prices.
func Publish(s *jobs.Store, c Config, confirmed bool, base int) error {
	return publish(s, c, confirmed, base, false)
}

// Republish is the way on after a loss. Limits that it does not name stay unknown:
// see Unsaid.
func Republish(s *jobs.Store, c Config, confirmed bool, base int) error {
	return publish(s, c, confirmed, base, true)
}

func publish(s *jobs.Store, c Config, confirmed bool, base int, lost bool) error {
	if !confirmed {
		return jobs.ErrConflict
	}
	return s.Locked(func() error {
		old, e := currentLocked(s)
		c.Repaired = nil
		if lost && e == nil {
			return jobs.ErrConflict // nothing is missing
		} else if lost && errors.As(e, &c.Repaired) {
			old.Version, e = c.Repaired.Last, nil
		}
		if e != nil {
			return e
		}
		if old.Version != base {
			return jobs.ErrConflict
		}
		c.Version, c.Listed = old.Version+1, true
		c.Schema = "ariadne.budget/v1"
		for _, v := range c.Prices {
			if v < 0 {
				return ErrLimit
			}
		}
		for i, m := range [][2]map[string]Limits{{c.Studies, old.Studies}, {c.Channels, old.Channels}} {
			for key, l := range m[0] {
				if l.Cost < 0 || l.Seconds < 0 || l.Processes < 0 || l.Count < 0 {
					return ErrLimit
				}
				// What was there before stays until the researcher takes it out.
				if was, ok := m[1][key]; ok && was == l {
					continue
				}
				study, channel, one := strings.Cut(key, "/")
				if _, _, ok := versionfs.ParseStudy(study); !ok {
					return &jobs.UnsaidError{Record: "額度上限 " + key, Study: study}
				}
				if one != (i == 1) || one && !versionfs.ID(channel) {
					return fmt.Errorf("%w：額度上限 %s 沒有對應的研究或通道", jobs.ErrConflict, key)
				}
			}
		}
		name := fmt.Sprintf("budget/v%d.json", c.Version)
		if _, e = s.Root.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return jobs.ErrConflict
		}
		if lost && c.Repaired.Exempt != "" { // from now on no work is excused for its age
			if e = s.SaveLocked(meteringFile, Metering{Schema: "ariadne.metering/v1", Legacy: []string{}}); e != nil {
				return e
			}
		}
		if base == 0 || lost { // so that it is only missing if somebody lost it
			if e = s.SaveLocked("budget/prices.json", Config{Schema: c.Schema, Version: base, Repaired: c.Repaired}); e != nil {
				return e
			}
		}
		if e = s.SaveLocked(name, c); e != nil {
			return e
		}
		if e = s.Boundary("price-version"); e != nil {
			return e
		}
		return s.SaveLocked("budget/prices.json", c)
	})
}

type State string

const (
	Reserved State = "reserved"
	Settled  State = "settled"
	Released State = "released"
)

type Commitment struct {
	Schema string `json:"schema"`
	JobID  string `json:"job_id"`
	// Version is that of the limits that the work was let out under, if there were
	// any. Earlier commitments do not say it.
	Version int `json:"budget_version,omitempty"`
	Request
	Amount  int64     `json:"amount"`
	Start   time.Time `json:"start"`
	State   State     `json:"state"`
	Settled struct {
		Seconds int64            `json:"seconds"`
		Usage   map[string]int64 `json:"usage"`
	} `json:"settled"`
}
type Metering struct {
	Schema string   `json:"schema"`
	Legacy []string `json:"legacy"`
}
type reservation struct {
	Request
	Amount int64            `json:"amount"`
	Start  time.Time        `json:"start"`
	Usage  map[string]int64 `json:"usage,omitempty"`
}

func file(id string) string { return "budget/reservations/" + id + ".json" }
func existing(s *jobs.Store, id string) (reservation, error) {
	var v reservation
	e := read(s, "reservations/"+id, &v)
	return v, e
}

// Confirm accepts a cost. For most work that is the most it may cost, and it can
// only be raised. For a search it is the price that the database asks now.
func Confirm(s *jobs.Store, id string, n int64, yes bool) error {
	if !yes {
		return jobs.ErrConflict
	}
	return s.Locked(func() error {
		j, e := s.Get(id)
		if e != nil || j.Waiting != "budget_confirm" && j.Waiting != "paused" {
			return jobs.ErrConflict
		}
		asked, exact := j.Asked()
		if exact && n != asked || !exact && n <= 0 {
			return jobs.ErrConflict
		}
		old, accepted, e := Confirmed(s, id)
		if e != nil || accepted && old > n && !exact {
			return jobs.ErrConflict
		}
		if accepted && old == n {
			return nil
		}
		var r Request
		if e = read(s, "queue/"+id, &r); e != nil {
			return e
		}
		t := taskOf(s, j)
		r.identify(t)
		if _, e = jobs.Owner("budget/queue/"+id+".json", r.Study, r.Synthetic); e != nil {
			return e
		}
		c, e := currentLocked(s)
		if e != nil {
			return e
		}
		held, e := lookup(s, id)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if held.identify(t); held.JobID != "" && (held.State != Reserved || held.Request != r || n < held.Amount && !exact) {
			return jobs.ErrConflict
		}
		if err := fits(s, c, id, r, n); err != nil {
			return err
		}
		if err := s.SaveLocked(fmt.Sprintf("budget/confirmations/%s/%d.json", id, n), n); err != nil {
			return err
		}
		if held.JobID != "" && n != held.Amount {
			held.Amount = n
			if e = persist(s, held); e != nil {
				return e
			}
		}
		return s.SaveLocked("budget/confirmed/"+id+".json", n)
	})
}

func add(total *int64, n int64) error {
	if n < 0 || math.MaxInt64-*total < n {
		return ErrLimit
	}
	*total += n
	return nil
}

// LocalProcess reports kinds of work that run a process on this machine.
func LocalProcess(kind string) bool { return kind == "preview" || kind == "run" || kind == "assist" }

// An ended job holds its amount until its usage is known, but no process.
func (a *Summary) include(v reservation, unknown, ended bool) error {
	a.Count++
	if add(&a.Seconds, v.Seconds) != nil {
		return ErrLimit
	}
	// A late usage does not show that the process is gone, only its end does.
	if v.Local && !ended {
		a.Processes++
	}
	if len(v.Usage) == 0 {
		if unknown && add(&a.Unknown, v.Amount) != nil {
			return ErrLimit
		}
		return add(&a.Committed, v.Amount)
	}
	for _, n := range v.Usage {
		if add(&a.Consumed, n) != nil {
			return ErrLimit
		}
	}
	return nil
}

func (a Summary) exceeded(l Limits) string {
	total := a.Consumed
	switch {
	case add(&total, a.Committed) != nil || add(&total, a.Queued) != nil || l.Cost > 0 && total > l.Cost:
		return "費用"
	case l.Seconds > 0 && a.Seconds > l.Seconds:
		return "牆鐘時間"
	case l.Processes > 0 && a.Processes > l.Processes:
		return "並行本機進程"
	case l.Count > 0 && a.Count > l.Count:
		return "次數"
	}
	return ""
}

// limit finds what applies to a study or to a channel of it. A limit from before
// says only the id. It may be meant for the other study with that id, and it is
// replaced as soon as this one has its own.
func limit(m map[string]Limits, r Request, rest string) (l Limits, sure bool) {
	if l, sure = m[versionfs.StudyName(r.Study, r.Synthetic == jobs.Synthetic)+rest]; sure {
		return l, true
	}
	l, old := m[r.Study+rest]
	return l, !old
}

// doubt is a use that says the id of the study and not whether it is synthetic.
type doubt struct {
	name string
	in   [3]bool
	add  func(*Summary) error
}

// totals include the study, its channel, and all uses of the selected grant.
// Callers hold dispatch.lock, including across the subsequent publication.
func totals(s *jobs.Store, r Request, except string, display bool) (out [3]Summary, unsure []doubt, e error) {
	count := func(name string, v Request, add func(*Summary) error) error {
		if v.Study != r.Study || v.Synthetic != r.Synthetic && v.Synthetic != jobs.Unsaid {
			return nil
		}
		in := [3]bool{true, v.Channel == r.Channel, v.Grant == r.Grant}
		if v.Synthetic == jobs.Unsaid {
			unsure = append(unsure, doubt{name, in, add})
			return nil
		}
		for i := range out {
			if in[i] {
				if e := add(&out[i]); e != nil {
					return e
				}
			}
		}
		return nil
	}
	e = scan(s, r.owner(), except, func(c Commitment, j *jobs.Job, e error) error {
		if e != nil {
			return e
		}
		v := projection(c)
		ended := len(v.Usage) > 0
		if j != nil {
			ended = j.Exec == "exited" || j.Exec == "abandoned"
		}
		unknown := display && j != nil && (j.CostState == "unknown" || j.Exec == "unverified")
		return count(authority(c.JobID), v.Request, func(a *Summary) error { return a.include(v, unknown, ended) })
	})
	if e != nil {
		return out, nil, e
	}
	// A confirmed job waiting for Continue already has a queue estimate.
	pending, e := s.Active()
	if e != nil {
		return out, nil, e
	}
	for _, j := range pending {
		if j.ID == except || j.Waiting != "budget_confirm" && j.Waiting != "paused" {
			continue
		}
		if _, e := s.Root.Stat(authority(j.ID)); e == nil {
			continue
		}
		var q Request
		n, accepted, e := Confirmed(s, j.ID)
		if e != nil {
			return out, nil, e
		}
		if !accepted {
			continue
		}
		if e = read(s, "queue/"+j.ID, &q); e != nil {
			return out, nil, e
		}
		q.identify(taskOf(s, j))
		if e = count("budget/queue/"+j.ID+".json", q, func(a *Summary) error {
			a.Count++
			if q.Local {
				a.Processes++
			}
			return errors.Join(add(&a.Queued, n), add(&a.Seconds, q.Seconds))
		}); e != nil {
			return out, nil, e
		}
	}
	return out, unsure, nil
}

func Check(s *jobs.Store, j *jobs.Job, r Request) (int64, error) {
	cost, _, e := allow(s, j, r)
	return cost, e
}

// allow also returns the version of the limits that the work would keep.
func allow(s *jobs.Store, j *jobs.Job, r Request) (cost int64, version int, e error) {
	if _, e = jobs.Owner("工作 "+j.ID, r.Study, r.Synthetic); e != nil {
		return 0, 0, e
	}
	c, e := currentLocked(s)
	if e != nil {
		return 0, 0, e
	}
	cost, e = c.allow(s, j, r)
	return cost, c.Version, e
}

func (c Config) allow(s *jobs.Store, j *jobs.Job, r Request) (int64, error) {
	var cost int64
	confirmed, accepted, e := Confirmed(s, j.ID)
	if e != nil {
		return 0, e
	}
	price, known := c.Prices[r.Price]
	asked, exact := j.Asked()
	if exact {
		// A table that says something else was not agreed to for this price.
		known, price = known && price == asked, asked
	}
	// other says that the price is not the one that was agreed to.
	other := func(agreed int64) bool { return price > agreed || exact && price != agreed }
	if j.Exec == "intent" || j.Exec == "started" {
		v, err := lookup(s, j.ID)
		held := v.Request
		held.identify(taskOf(s, j))
		if err != nil || v.State != Reserved || held.Study != r.Study || held.Synthetic != r.Synthetic || v.Channel != r.Channel || v.Grant != r.Grant || v.Local != r.Local || v.Price != r.Price {
			return 0, fmt.Errorf("%s: %w", authority(j.ID), jobs.ErrUnverified)
		}
		if err = project(s, v); err != nil {
			return 0, err
		}
		cost = v.Amount
		r.Seconds = v.Seconds
		if r.Price != "" && (!known && !accepted || other(cost)) {
			return 0, Queue(s, j, r)
		}
	} else if r.Price != "" {
		_, qerr := s.Root.Stat("budget/queue/" + j.ID + ".json")
		if !known && !accepted || accepted && other(confirmed) || qerr == nil && !accepted {
			return 0, Queue(s, j, r)
		}
		cost = max(price, confirmed)
	}
	return cost, fits(s, c, j.ID, r, cost)
}

func fits(s *jobs.Store, c Config, id string, r Request, cost int64) error {
	if c.Unsaid(r.owner()) {
		return ErrUnsaid
	}
	a, unsure, e := totals(s, r, id, false)
	if e != nil {
		return e
	}
	study, sure := limit(c.Studies, r, "")
	channel, surely := limit(c.Channels, r, "/"+r.Channel)
	for i, x := range []struct {
		Limits
		sure bool
	}{{study, sure}, {channel, surely}, {r.Limits, true}} {
		if err := a[i].include(reservation{Request: r, Amount: cost}, false, false); err != nil {
			return err
		}
		what := a[i].exceeded(x.Limits)
		if what != "" && x.sure {
			return fmt.Errorf("%w（%s的%s）", ErrLimit, [...]string{"研究", "通道", "授予"}[i], what)
		}
		if what != "" {
			return &jobs.UnsaidError{Record: fmt.Sprintf("budget/v%d.json 的上限", c.Version), Study: r.Study}
		}
		// What is in doubt matters only if the limit does not hold with it.
		for _, d := range unsure {
			if d.in[i] && (d.add(&a[i]) != nil || a[i].exceeded(x.Limits) != "") {
				return &jobs.UnsaidError{Record: d.name, Study: r.Study}
			}
		}
	}
	return nil
}

func Queue(s *jobs.Store, j *jobs.Job, r Request) error {
	if err := s.SaveLocked("budget/queue/"+j.ID+".json", r); err != nil {
		return err
	}
	return jobs.ErrBudget
}
func Reserve(s *jobs.Store, j *jobs.Job, r Request) error {
	cost, version, e := allow(s, j, r)
	if e != nil {
		return e
	}
	v, e := lookup(s, j.ID)
	if errors.Is(e, os.ErrNotExist) {
		v = Commitment{Schema: "ariadne.commitment/v1", JobID: j.ID, Request: r, Start: time.Now().UTC(), Amount: cost, State: Reserved}
	} else if e != nil {
		return e
	} else if v.identify(taskOf(s, j)); v.State != Reserved || v.Request != r {
		return jobs.ErrConflict
	}
	v.Amount, v.Version = max(v.Amount, cost), version
	return persist(s, v)
}
func Release(s *jobs.Store, j *jobs.Job) error {
	v, e := lookup(s, j.ID)
	if errors.Is(e, os.ErrNotExist) {
		if !expected(j) {
			return nil
		}
		// Work registered before metering has at most the old reservation.
		m, err := meter(s, "")
		if err != nil {
			return err
		}
		if slices.Contains(m.Legacy, j.ID) {
			if v, err = legacy(s, j.ID, j, taskOf(s, j)); err != nil {
				return err
			}
			if v.Schema == "" && (j.Kind == "run" || j.Kind == "preview") && len(j.GrantIDs) == 0 {
				return nil
			}
		}
		if v.Schema == "" {
			return fmt.Errorf("%s: %w", authority(j.ID), jobs.ErrUnverified)
		}
	} else if e != nil {
		return e
	}
	if v.State == Settled {
		return jobs.ErrConflict
	}
	v.State = Released
	return persist(s, v)
}

// Usage can arrive long after the work stopped. Charge only the recorded run.
// Without a recorded end, the reserved wall time bounds what it can have used.
func elapsed(j *jobs.Job, v Commitment) int64 {
	start := v.Start
	if t, e := time.Parse(time.RFC3339Nano, j.Began); e == nil && t.After(start) {
		start = t
	}
	seconds := func(d time.Duration) int64 { return max(0, int64(math.Ceil(d.Seconds()))) }
	end, e := time.Parse(time.RFC3339Nano, j.Ended)
	if e == nil {
		return seconds(end.Sub(start))
	}
	n := seconds(time.Since(start))
	if v.Seconds > 0 {
		n = min(n, v.Seconds)
	}
	return n
}
func Charge(s *jobs.Store, j *jobs.Job, key string, n int64) error {
	if j.Exec != "exited" && j.Exec != "unverified" || key == "" || n < 0 {
		return jobs.ErrConflict
	}
	v, e := lookup(s, j.ID)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) {
			m, err := meter(s, "")
			if err == nil && slices.Contains(m.Legacy, j.ID) && key == "local" {
				return nil
			}
		}
		return e
	}
	if v.State == Released {
		return jobs.ErrConflict
	}
	if prev, ok := v.Settled.Usage[key]; ok {
		if prev != n {
			return jobs.ErrConflict
		}
		return project(s, v)
	}
	if v.State == Settled && j.OneCharge() {
		return jobs.ErrConflict
	}
	if v.State == Reserved {
		v.State = Settled
		v.Settled.Usage = map[string]int64{}
		v.Settled.Seconds = elapsed(j, v)
	}
	v.Settled.Usage[key] = n
	return persist(s, v)
}

// Status counts what certainly belongs to the study.
func Status(s *jobs.Store, study refs.Study, channel string) (result Summary, err error) {
	err = s.Locked(func() error {
		c, e := currentLocked(s)
		if e != nil {
			return e
		}
		r := Request{Study: study.ID, Synthetic: jobs.KindOf(study.Synthetic), Channel: channel}
		a, _, e := totals(s, r, "", true)
		if e != nil {
			return e
		}
		result = a[0]
		l, sure := limit(c.Studies, r, "")
		if channel != "" {
			result = a[1]
			l, sure = limit(c.Channels, r, "/"+channel)
		}
		if sure {
			result.Limits = l
		}
		return nil
	})
	return
}
