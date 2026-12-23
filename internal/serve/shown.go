package serve

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

var errUnrecorded = errors.New("活动日志写不进，所以不显示估计值")

// census knows which run belongs to which study. A verified archive does not
// change its study, so each is read once.
type census struct {
	runs string

	mu      sync.Mutex
	studies map[string]refs.Study
}

// counted are the runs that matter to a study: those of it that can be used, those
// of it that cannot, and those that do not even say whose they are.
type counted struct{ whole, damaged, unknown []string }

func (c *census) of(study refs.Study) (out counted, e error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	dirs, e := os.ReadDir(c.runs)
	if e != nil {
		return out, e
	}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		s, known := c.studies[d.Name()]
		if !known {
			dir := c.runs + "/" + d.Name()
			r := lineage.Open(dir)
			if !r.Eligibility.OK() {
				id, synthetic, e := lineage.Owner(dir)
				if e != nil {
					out.unknown = append(out.unknown, d.Name())
				} else if (refs.Study{ID: id, Synthetic: synthetic}) == study {
					out.damaged = append(out.damaged, d.Name())
				}
				continue
			}
			s = refs.Study{ID: r.Declaration.Study.ID, Synthetic: r.Declaration.Synthetic}
			c.studies[d.Name()] = s
		}
		if s == study {
			out.whole = append(out.whole, d.Name())
		}
	}
	return out, nil
}

// Seen is a run whose estimate the researcher is about to see.
type Seen struct {
	Study  refs.Study
	Run    string
	SHA256 string
}

// ShownLog writes down which results the researcher saw, before they are shown.
// It notes a run once for each surface, as long as the process lives.
type ShownLog struct {
	*census
	workspace string
	process   string

	noted sync.Map
}

func (x Seen) ref() refs.Ref {
	return refs.Ref{Study: x.Study, Kind: "run", ID: x.Run, SHA256: x.SHA256}
}

func OpenShownLog(runs, workspace string) *ShownLog {
	return &ShownLog{census: &census{runs: runs, studies: map[string]refs.Study{}}, workspace: workspace, process: rand.Text()}
}

func (l *ShownLog) store(study refs.Study) *session.Store {
	return &session.Store{Workspace: l.workspace, Study: study.ID}
}

// Cover notes that from now on every result of a study is written down. Whoever
// has runs already may have seen theirs.
func (l *ShownLog) Cover(study refs.Study) error {
	if _, done := l.noted.Load(study); done {
		return nil
	}
	started := func() (bool, error) {
		log, e := l.store(study).Events()
		for _, x := range log {
			if x.Type == session.CoverageStarted && x.Shown.Synthetic == study.Synthetic {
				return true, nil
			}
		}
		return false, e
	}
	done, e := started()
	if e != nil {
		return e
	}
	if !done {
		runs, e := l.of(study)
		if e != nil {
			return e
		}
		_, e = l.store(study).Append(session.Event{Actor: "researcher", Type: session.CoverageStarted, RequestID: "coverage-" + hashed([]byte(study.Dir()))[:32],
			Shown: &session.Shown{Synthetic: study.Synthetic, Older: len(runs.whole)+len(runs.damaged)+len(runs.unknown) > 0}})
		// Another process may have been first, with another answer about the runs.
		if e != nil {
			if done, _ := started(); !done {
				return e
			}
		}
	}
	l.noted.Store(study, true)
	return nil
}

// Note comes before an answer with estimates. If it fails, the answer must not
// be given.
func (l *ShownLog) Note(surface string, runs ...Seen) error {
	for _, x := range runs {
		key := surface + "\n" + x.Run
		if _, done := l.noted.Load(key); done {
			continue
		}
		if e := l.Cover(x.Study); e != nil {
			return errors.Join(errUnrecorded, e)
		}
		_, e := l.store(x.Study).Append(session.Event{Actor: "researcher", Type: session.ResultShown, RequestID: "shown-" + hashed([]byte(l.process + "\n" + key))[:32], Surface: surface,
			Shown: &session.Shown{Synthetic: x.Study.Synthetic, Run: x.Run, RunSHA256: x.SHA256}})
		if e != nil {
			return errors.Join(errUnrecorded, e)
		}
		l.noted.Store(key, true)
	}
	return nil
}

// Events tells the models what was seen. The coverage starts here at the latest,
// so a rule that is written before there is any run is known to be.
func (l *ShownLog) Events(study refs.Study) ([]causal.Event, bool, error) {
	if e := l.Cover(study); e != nil {
		return nil, false, e
	}
	log, e := l.store(study).Events()
	if e != nil {
		return nil, false, e
	}
	out, whole := []causal.Event{}, true
	for _, x := range log {
		one := causal.Event{Seq: int(x.Seq), Kind: "other"}
		if x.Type == "log_repaired" {
			whole = false // a line was lost
		}
		if x.Shown != nil && x.Shown.Synthetic == study.Synthetic {
			one.Kind, one.Older = x.Type, x.Shown.Older
			if x.Type == session.ResultShown {
				one.Run = new(Seen{study, x.Shown.Run, x.Shown.RunSHA256}.ref())
			}
		}
		out = append(out, one)
	}
	return out, whole, nil
}

// SeenIn lists the runs whose estimates a table of contrasts has.
func SeenIn(t *contrast.Table) []Seen {
	out := []Seen{}
	for _, r := range t.Rows {
		if r.Estimate != nil {
			out = append(out, Seen{refs.Study{ID: r.Study, Synthetic: r.Synthetic}, r.Run, r.RunSHA256})
		}
	}
	return out
}

// SeenInSweep does the same for the summary of a sweep.
func (l *ShownLog) SeenInSweep(s *branch.Summary) ([]Seen, error) {
	out := []Seen{}
	for _, r := range s.Rows {
		if r.Estimate == "" {
			continue
		}
		x, e := l.Archived(r.Run)
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, nil
}

// Archived finds what the log says about a run that can be used.
func (l *ShownLog) Archived(id string) (Seen, error) {
	if !plainID.MatchString(id) {
		return Seen{}, lineage.ErrNotFound
	}
	raw, e := os.ReadFile(l.runs + "/" + id + "/run.json")
	if errors.Is(e, os.ErrNotExist) {
		e = lineage.ErrNotFound
	}
	if e != nil {
		return Seen{}, e
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, known := l.studies[id]
	if !known {
		r := lineage.Open(l.runs + "/" + id)
		if !r.Eligibility.OK() {
			return Seen{}, lineage.ErrIneligible
		}
		s = refs.Study{ID: r.Declaration.Study.ID, Synthetic: r.Declaration.Synthetic}
		l.studies[id] = s
	}
	return Seen{s, id, hashed(raw)}, nil
}

// shown is for the answers that a run is read for. It answers itself when the
// log cannot be written.
func (a *api) shown(w http.ResponseWriter, surface string, runs ...string) bool {
	if a.desk == nil {
		return true
	}
	for _, id := range runs {
		x, e := a.desk.bench.Shown.Archived(id)
		if e == nil {
			e = a.desk.bench.Shown.Note(surface, x)
		}
		if e != nil {
			refuse(w, e)
			return false
		}
	}
	return true
}

// seen is for a task, whose material has the results of its base run.
func (d *desk) seen(run string) error {
	x, e := d.bench.Shown.Archived(run)
	if e != nil {
		return e
	}
	return d.bench.Shown.Note("task", x)
}

// shownIn looks for estimates in what the older routes return.
func (d *desk) shownIn(value any) error {
	switch v := value.(type) {
	case *contrast.Table:
		return d.bench.Shown.Note("contrast", SeenIn(v)...)
	case *branch.SweepState:
		if v.Summary != nil {
			return d.shownIn(v.Summary)
		}
	case *branch.Summary:
		runs, e := d.bench.Shown.SeenInSweep(v)
		if e != nil {
			return e
		}
		return d.bench.Shown.Note("sweep", runs...)
	}
	return nil
}

// withBound adds the model that a derived run was proposed for. Any other run
// is answered as before.
func (a *api) withBound(id string, maps *lineage.Maps) (any, error) {
	if a.desk == nil {
		return maps, nil
	}
	var made struct {
		Derivation json.RawMessage `json:"derivation"`
	}
	raw, e := a.runs.ReadFile(id + "/run.json")
	if e != nil || json.Unmarshal(raw, &made) != nil || len(made.Derivation) == 0 || string(made.Derivation) == "null" {
		return maps, e
	}
	x, e := a.desk.bench.Shown.Archived(id)
	if e != nil {
		return nil, e
	}
	theory, state, e := a.desk.bench.Models.BoundTheory(x.Study, x.ref())
	if errors.Is(e, refs.ErrNotFound) {
		return maps, nil
	}
	if e == nil && theory != nil {
		e = a.desk.bench.Shown.Note("bound_map", x)
	}
	return struct {
		*lineage.Maps
		Bound *lineage.Theory `json:"bound_theory"`
		State string          `json:"bound_state"`
	}{maps, theory, state}, e
}

func (a *api) locateBound(w http.ResponseWriter, ctx lineage.Context, to string) {
	if a.desk == nil {
		failure(w, lineage.ErrNotFound)
		return
	}
	x, e := a.desk.bench.Shown.Archived(ctx.Run)
	var found causal.Located
	if e == nil {
		found, e = a.desk.bench.Models.LocateBound(x.Study, x.ref(), ctx.Object.ID, to)
	}
	if e != nil {
		refuse(w, e)
		return
	}
	reply(w, 200, found)
}
