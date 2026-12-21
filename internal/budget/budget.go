// Package budget accounts for commitments in the dispatch critical section.
// Amounts are integral units of the researcher's price table.
package budget

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

var ErrLimit = errors.New("超过额度上限")

type Limits struct {
	Cost      int64 `json:"cost,omitempty"`
	Seconds   int64 `json:"seconds,omitempty"`
	Processes int   `json:"processes,omitempty"`
	Count     int   `json:"count,omitempty"`
}

type Config struct {
	Schema   string            `json:"schema"`
	Version  int               `json:"version"`
	Studies  map[string]Limits `json:"studies"`
	Channels map[string]Limits `json:"channels"`
	Prices   map[string]int64  `json:"prices"`
}

type Request struct {
	Study   string `json:"study"`
	Channel string `json:"channel"`
	Grant   string `json:"grant"`
	Limits  Limits `json:"limits"`
	Price   string `json:"price"`
	Local   bool   `json:"local"`
	Seconds int64  `json:"seconds"`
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

func Current(s *jobs.Store) (Config, error) {
	var c Config
	e := read(s, "prices", &c)
	if errors.Is(e, os.ErrNotExist) {
		return c, nil
	}
	return c, e
}

func Publish(s *jobs.Store, c Config, confirmed bool) error {
	if !confirmed {
		return jobs.ErrConflict
	}
	return s.Locked(func() error {
		old, e := Current(s)
		if e != nil {
			return e
		}
		c.Version = old.Version + 1
		c.Schema = "ariadne.budget/v1"
		for _, v := range c.Prices {
			if v < 0 {
				return ErrLimit
			}
		}
		for _, m := range []map[string]Limits{c.Studies, c.Channels} {
			for _, l := range m {
				if l.Cost < 0 || l.Seconds < 0 || l.Processes < 0 || l.Count < 0 {
					return ErrLimit
				}
			}
		}
		if e = s.SaveLocked(fmt.Sprintf("budget/v%d.json", c.Version), c); e != nil {
			return e
		}
		return s.SaveLocked("budget/prices.json", c)
	})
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

func Confirm(s *jobs.Store, id string, n int64, yes bool) error {
	if !yes || n <= 0 {
		return jobs.ErrConflict
	}
	return s.Locked(func() error {
		j, e := s.Get(id)
		if e != nil || j.Waiting != "budget_confirm" {
			return jobs.ErrConflict
		}
		var old int64
		if e = read(s, "confirmed/"+id, &old); !errors.Is(e, os.ErrNotExist) {
			if e == nil && old == n {
				return nil
			}
			return jobs.ErrConflict
		}
		var r Request
		if e = read(s, "queue/"+id, &r); e != nil {
			return e
		}
		c, e := Current(s)
		if e != nil {
			return e
		}
		if err := fits(s, c, id, r, n); err != nil {
			return err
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

func (a *Summary) include(v reservation, unknown bool) error {
	a.Count++
	if add(&a.Seconds, v.Seconds) != nil {
		return ErrLimit
	}
	if len(v.Usage) == 0 {
		if v.Local {
			a.Processes++
		}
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

func (a Summary) fits(l Limits) bool {
	total := a.Consumed
	return add(&total, a.Committed) == nil && add(&total, a.Queued) == nil && (l.Cost == 0 || total <= l.Cost) && (l.Seconds == 0 || a.Seconds <= l.Seconds) && (l.Processes == 0 || a.Processes <= l.Processes) && (l.Count == 0 || a.Count <= l.Count)
}

// Totals include the study, its channel, and all uses of the selected grant.
// Callers hold dispatch.lock, including across the subsequent publication.
func totals(s *jobs.Store, r Request, except string, display bool) ([3]Summary, error) {
	var out [3]Summary
	entries, e := fs.ReadDir(s.Root.FS(), "budget/reservations")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return out, e
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if id == except {
			continue
		}
		v, e := existing(s, id)
		if e != nil {
			return out, e
		}
		if v.Study != r.Study {
			continue
		}
		unknown := false
		if display && len(v.Usage) == 0 {
			if j, err := s.Get(id); err == nil {
				unknown = j.CostState == "unknown" || j.Exec == "unverified"
			}
		}
		for i, ok := range []bool{true, v.Channel == r.Channel, v.Grant == r.Grant} {
			if ok {
				if e = out[i].include(v, unknown); e != nil {
					return out, e
				}
			}
		}
	}
	// A confirmed job waiting for Continue already has a queue estimate.
	pending, e := s.Active()
	if e != nil {
		return out, e
	}
	for _, j := range pending {
		if j.ID == except || j.Waiting != "budget_confirm" {
			continue
		}
		var q Request
		var n int64
		if e = read(s, "confirmed/"+j.ID, &n); errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return out, e
		}
		if e = read(s, "queue/"+j.ID, &q); e != nil {
			return out, e
		}
		if q.Study != r.Study {
			continue
		}
		for i, ok := range []bool{true, q.Channel == r.Channel, q.Grant == r.Grant} {
			if !ok {
				continue
			}
			out[i].Count++
			if q.Local {
				out[i].Processes++
			}
			if add(&out[i].Queued, n) != nil || add(&out[i].Seconds, q.Seconds) != nil {
				return out, ErrLimit
			}
		}
	}
	return out, nil
}

func Check(s *jobs.Store, j *jobs.Job, r Request) (int64, error) {
	c, e := Current(s)
	if e != nil {
		return 0, e
	}
	var cost int64
	if j.Exec == "intent" || j.Exec == "started" {
		v, err := existing(s, j.ID)
		if err != nil || v.Study != r.Study || v.Channel != r.Channel || v.Grant != r.Grant || v.Local != r.Local || v.Price != r.Price || len(v.Usage) != 0 {
			return 0, jobs.ErrUnverified
		}
		cost = v.Amount
		r.Seconds = v.Seconds
	} else if r.Price != "" {
		var known bool
		cost, known = c.Prices[r.Price]
		var confirmed int64
		if e = read(s, "confirmed/"+j.ID, &confirmed); e == nil {
			cost = confirmed
		} else if !errors.Is(e, os.ErrNotExist) {
			return 0, e
		} else if !known {
			return 0, jobs.ErrBudget
		} else if _, err := s.Root.Lstat("budget/queue/" + j.ID + ".json"); err == nil {
			// Updating the price table is not a confirmation of this call.
			return 0, jobs.ErrBudget
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	return cost, fits(s, c, j.ID, r, cost)
}

func fits(s *jobs.Store, c Config, id string, r Request, cost int64) error {
	a, e := totals(s, r, id, false)
	if e != nil {
		return e
	}
	for i, l := range []Limits{c.Studies[r.Study], c.Channels[r.Study+"/"+r.Channel], r.Limits} {
		if a[i].include(reservation{Request: r, Amount: cost}, false) != nil || !a[i].fits(l) {
			return ErrLimit
		}
	}
	return nil
}

func Reserve(s *jobs.Store, j *jobs.Job, r Request) error {
	if v, e := existing(s, j.ID); e == nil {
		if v.Request != r || len(v.Usage) != 0 {
			return jobs.ErrConflict
		}
		return nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	cost, e := Check(s, j, r)
	if errors.Is(e, jobs.ErrBudget) {
		if err := s.SaveLocked("budget/queue/"+j.ID+".json", r); err != nil {
			return err
		}
	}
	if e != nil {
		return e
	}
	return s.SaveLocked(file(j.ID), reservation{Request: r, Amount: cost, Start: time.Now().UTC()})
}

func Release(s *jobs.Store, j *jobs.Job) error {
	v, e := existing(s, j.ID)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if len(v.Usage) > 0 {
		return jobs.ErrConflict
	}
	return s.Root.Remove(file(j.ID))
}

func Charge(s *jobs.Store, j *jobs.Job, key string, n int64) error {
	v, e := existing(s, j.ID)
	if e != nil {
		return e
	}
	if prev, ok := v.Usage[key]; ok {
		if prev != n {
			return jobs.ErrConflict
		}
		return nil
	}
	if key == "" || n < 0 {
		return jobs.ErrConflict
	}
	if v.Usage == nil {
		v.Usage = map[string]int64{}
		v.Seconds = max(0, int64(math.Ceil(time.Since(v.Start).Seconds())))
	}
	v.Usage[key] = n
	return s.SaveLocked(file(j.ID), v)
}

func Status(s *jobs.Store, study, channel string) (result Summary, err error) {
	err = s.Locked(func() error {
		c, e := Current(s)
		if e != nil {
			return e
		}
		a, e := totals(s, Request{Study: study, Channel: channel}, "", true)
		if e != nil {
			return e
		}
		result = a[0]
		result.Limits = c.Studies[study]
		if channel != "" {
			result = a[1]
			result.Limits = c.Channels[study+"/"+channel]
		}
		return nil
	})
	return
}
