package serve

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// ledger keeps literature searches among the jobs of the workspace.
type ledger struct {
	*Bench
	s *jobs.Store
}

// outgoing is the record of a query that may leave the machine.
type outgoing struct {
	Schema    string        `json:"schema"`
	ID        string        `json:"id"`
	RequestID string        `json:"request_id"`
	Study     refs.Study    `json:"study"`
	Job       string        `json:"job,omitempty"` // the tool call of an assistant
	Seat      string        `json:"seat,omitempty"`
	Query     library.Query `json:"query"`
	At        time.Time     `json:"at"`
}

const outgoingSchema = "ariadne.search-egress/v1"

func outgoingFile(id string) string { return "search-egress/" + id + ".json" }

func (o outgoing) by() refs.Actor {
	if o.Job == "" {
		return refs.Researcher()
	}
	return refs.Assistant(o.Job, o.Seat)
}

func hashed(b []byte) string { x := sha256.Sum256(b); return hex.EncodeToString(x[:]) }

// Search runs the literature searches of this workspace.
func (b *Bench) Search() *library.Search {
	l := ledger{b, b.d.Jobs()}
	return &library.Search{Store: b.Library, Adapters: b.adapters, Ledger: l, Guard: l.guard, Now: time.Now}
}

// guard keeps one record for each request. What it refuses leaves no record.
func (l ledger) guard(study refs.Study, by refs.Actor, request string, q library.Query) (string, error) {
	if e := l.clean(study, q); e != nil {
		return "", e
	}
	job, seat := by.Seat()
	want := outgoing{Schema: outgoingSchema, ID: "search-" + hashed([]byte(request))[:32], RequestID: request, Study: study, Job: job, Seat: seat, Query: q, At: time.Now().UTC()}
	return want.ID, l.s.Locked(func() error {
		e := l.s.CreateLocked(outgoingFile(want.ID), want)
		if !errors.Is(e, os.ErrExist) {
			return e
		}
		old, e := l.outgoing(want.ID)
		want.At = old.At
		if e == nil && !same(old, want) {
			e = refs.ErrConflict
		}
		return e
	})
}

func (l ledger) outgoing(id string) (o outgoing, e error) {
	raw, e := l.root.ReadFile(outgoingFile(id))
	if e == nil && (json.Unmarshal(raw, &o) != nil || o.Schema != outgoingSchema || o.ID != id) {
		e = jobs.ErrUnverified
	}
	return o, e
}

// clean refuses a query that carries text which may not leave: of the library
// beyond what is printed on the cover of a source, or of the records of any run
// of the study. The latter goes through the check of every other delivery.
func (b *Bench) clean(study refs.Study, q library.Query) error {
	if _, scripted := b.adapters[q.Library].(*library.Scripted); scripted && !study.Synthetic {
		return &library.Refused{Reasons: []string{"synthetic_library"}}
	}
	words := []string{q.Library, q.Discipline, q.Query}
	for k, v := range q.Filters {
		words = append(words, k, v)
	}
	text := strings.Join(words, "\n")
	e := b.Library.Read(study, func(r *library.Reader) error {
		covers, e := covered(r)
		if e != nil {
			return e
		}
		return r.Withheld(text, covers)
	})
	if e != nil {
		return e
	}
	runs, e := b.Shown.of(study)
	if e != nil {
		return e
	}
	if doubt := slices.Concat(runs.damaged, runs.unknown); len(doubt) > 0 {
		return fmt.Errorf("%w：运行 %s 无法核验，不能确认检索式里没有它的记录原文", egress.ErrRestricted, strings.Join(doubt, "、"))
	}
	for _, id := range runs.whole {
		c, e := b.catalog(id)
		if e != nil {
			return fmt.Errorf("%w：运行 %s 没有声明完整的记录栏位，无法核对检索式", egress.ErrRestricted, id)
		}
		if c.Log([]byte(text)) == "" {
			return egress.ErrRestricted
		}
	}
	return nil
}

// covered lists what a reader sees on the outside of each source.
func covered(r *library.Reader) ([]library.Visible, error) {
	ids, e := r.IDs("source")
	if e != nil {
		return nil, e
	}
	out := []library.Visible{}
	for _, id := range ids {
		o, e := r.Latest("source", id)
		if e != nil {
			return nil, e
		}
		s, e := refs.Read[library.Source](o)
		if e != nil {
			return nil, e
		}
		out = append(out, library.Visible{Source: o.Ref, Level: "metadata", Title: s.Title, Authors: s.Authors, Venue: s.Venue, DOI: s.DOI})
	}
	return out, nil
}

// catalog reads the records of a run once. An archive does not change.
func (b *Bench) catalog(id string) (*egress.Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c := b.catalogs[id]; c != nil {
		return c, nil
	}
	r := lineage.Open(b.runs + "/" + id)
	if !r.Eligibility.OK() {
		return nil, lineage.ErrIneligible
	}
	level := r.Declaration.Levels["record"]
	fields := egress.Fields{Key: level.Key, Account: level.Columns["account"], Text: level.Columns["text"]}
	// A label only matters for a selection. Any other column will do for one.
	f, e := os.Open(b.runs + "/" + id + "/" + level.File)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	names, e := csv.NewReader(f).Read()
	if e != nil {
		return nil, e
	}
	for _, name := range names {
		if name != fields.Key && name != fields.Account && name != fields.Text {
			fields.Label = cmp.Or(fields.Label, name)
		}
	}
	c, e := egress.Open(b.runs, id, fields)
	if e == nil {
		b.catalogs[id] = c
	}
	return c, e
}

func binding(t library.Task) jobs.SearchBinding {
	x := jobs.SearchBinding{Library: t.Library, QuerySHA256: t.QuerySHA256, FiltersSHA256: t.FiltersSHA256, Disciplines: t.Disciplines, Egress: t.Egress}
	x.Study.ID, x.Study.Synthetic = t.Study.ID, t.Study.Synthetic
	return x
}

// state says how far a search came. A prepared one may still wait for the
// researcher.
func state(j *jobs.Job) string {
	switch {
	case j.Exec == "exited" && j.Receipt != nil:
		return library.Finished
	case j.Exec == "abandoned" || j.Exec == "exited" && j.Outcome == "blocked":
		return library.NotRun
	case j.Exec == "started":
		return library.Sent
	case j.Exec == "registered" || j.Exec == "reserved" || j.Exec == "intent":
		return library.Prepared
	}
	return library.Unverified
}

func (l ledger) Find(t library.Task) (string, string, error) {
	j, e := l.s.Searched(t.RequestID)
	if e != nil || j == nil {
		return "", "", e
	}
	old, e := j.Search()
	want := binding(t)
	want.Egress, want.Price = old.Egress, old.Price
	if e != nil || j.Parent != t.Parent || !same(old, want) {
		return "", "", errors.Join(refs.ErrConflict, e)
	}
	return j.ID, state(j), nil
}

func (l ledger) Register(t library.Task) (string, string, error) {
	b, task, e := l.bind(t)
	if e != nil {
		return "", "", e
	}
	j, e := l.s.PrepareSearch(b, task)
	if e != nil {
		return "", "", e
	}
	// Another caller may have been first.
	if id, _, e := l.Find(t); e != nil || id != j.ID {
		return "", "", errors.Join(refs.ErrConflict, e)
	}
	if j.Waiting == "budget_confirm" {
		if n, e := budget.Confirmed(l.s, j.ID); e != nil || n == 0 {
			return "", "", errors.Join(jobs.ErrBudget, e)
		}
		if j, e = l.s.ResumeSearch(j.ID); e != nil {
			return "", "", e
		}
	}
	switch j.Waiting {
	case "budget_confirm":
		return "", "", jobs.ErrBudget
	case "paused":
		return "", "", jobs.ErrRisk
	}
	return j.ID, state(j), nil
}

// bind registers the search of the researcher as a task of its own, and that of
// an assistant below the call that asked for it.
func (l ledger) bind(t library.Task) (b jobs.Binding, task jobs.Task, e error) {
	x := binding(t)
	x.Price = l.adapters[t.Library].Describe().Price
	args, e := json.Marshal(x)
	if e != nil {
		return b, task, e
	}
	p, e := policy.Current(l.s, t.Study.ID)
	if e != nil {
		return b, task, e
	}
	name := "search-" + hashed([]byte(t.RequestID))[:32]
	b = jobs.Binding{RequestID: t.RequestID, Kind: jobs.LibrarySearch, TaskID: name, Parent: t.Parent, StepKey: name, OriginStep: name,
		Executor: policy.Local(), PolicyVersion: p.Version, Args: args, ArgumentsSHA256: hashed(args)}
	task = jobs.Task{ID: name, Study: t.Study.ID, Goal: "检索文献", Channel: "local", By: "researcher"}
	if t.Parent != "" {
		parent, e := l.s.Get(t.Parent)
		if e != nil {
			return b, task, e
		}
		if raw, e := l.root.ReadFile("tasks/" + parent.TaskID + "/task.json"); e != nil || json.Unmarshal(raw, &task) != nil {
			return b, task, errors.Join(jobs.ErrUnverified, e)
		}
		b.TaskID, b.Executor = parent.TaskID, parent.Executor
	}
	b.GrantIDs = p.Given(b.Executor, "search_library")
	return b, task, nil
}

// Send needs no check of the query: every request that is not sent yet goes
// through the guard first.
func (l ledger) Send(job string) (func(), error) { return l.s.SendSearch(job) }
func (l ledger) Hold(job string) (func(), error) { return l.s.HoldSearch(job) }

// Finish charges what the database asks for each request that it counted. If
// that is not known, the cost stays open for the researcher.
func (l ledger) Finish(job string, r library.Receipt) error {
	j, e := l.s.Get(job)
	if e != nil {
		return e
	}
	x, e := j.Search()
	if e != nil {
		return e
	}
	var amount *int64
	if n, ok := r.Usage["cost"]; ok {
		amount = &n
	} else if n, ok := r.Usage["requests"]; ok {
		n *= x.Price
		amount = &n
	}
	return l.s.FinishSearch(job, r.ResultsSHA256, r.ProviderRequestID, amount)
}
func (l ledger) Lost(job string) error { return l.s.LoseSearch(job) }
func (l ledger) NotRun(job string, e library.LookupNotFound) error {
	j, err := l.s.Get(job)
	if err != nil {
		return err
	}
	x, err := j.Search()
	if err != nil || e.Adapter != x.Library || e.ClientToken != job || e.At.IsZero() || len(e.ResponseSHA256) != 64 {
		return errors.Join(jobs.ErrUnverified, err)
	}
	return l.s.VoidSearch(job, e)
}

// pending lists the searches whose outcome or receipt is still open.
func (l ledger) pending() ([]library.Pending, error) {
	list, e := l.s.Active()
	if e != nil {
		return nil, e
	}
	out := []library.Pending{}
	for _, j := range list {
		x, e := j.Search()
		if e != nil || state(j) == library.Prepared {
			continue
		}
		o, e := l.outgoing(x.Egress)
		if e != nil {
			return nil, e
		}
		out = append(out, library.Pending{Job: j.ID, Study: o.Study, By: o.by(), Query: o.Query})
	}
	return out, nil
}

// Reconcile asks the databases what became of the searches that an earlier
// process left, and never sends one again.
func (b *Bench) Reconcile(ctx context.Context) error {
	s := b.Search()
	list, e := s.Ledger.(ledger).pending()
	for _, p := range list {
		one, cancel := context.WithTimeout(ctx, time.Minute)
		_, x := s.Reconcile(one, p)
		cancel()
		e = errors.Join(e, x)
	}
	return e
}

// script is a database of synthetic answers, for synthetic studies only.
type script struct {
	Schema  string                     `json:"schema"`
	About   library.Describe           `json:"about"`
	Answers map[string]library.Results `json:"answers"`
	Lose    []string                   `json:"lose"`
}

// scripted opens the databases that a workspace plays from a script. A real one
// needs the access of the researcher and is not installed yet.
func scripted(root *os.Root) (map[string]library.Searcher, []*os.Root, error) {
	out := map[string]library.Searcher{}
	names, e := entriesOf(root, "library-scripts")
	if e != nil {
		return nil, nil, e
	}
	var open []*os.Root
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !plainID.MatchString(id) {
			continue
		}
		var x script
		raw, e := root.ReadFile("library-scripts/" + name)
		if e != nil || !input(raw, &x) || x.Schema != "ariadne.library-script/v1" || x.About.ID != id {
			return nil, open, errors.Join(fmt.Errorf("检索剧本 %s 无效", name), e)
		}
		a := &library.Scripted{About: x.About, Answers: x.Answers, Lose: map[string]bool{}}
		for _, words := range x.Lose {
			a.Lose[words] = true
		}
		if x.About.Lookup {
			if e = root.MkdirAll("library-scripts/"+id, 0700); e == nil {
				a.Taken, e = root.OpenRoot("library-scripts/" + id)
			}
			if e != nil {
				return nil, open, e
			}
			open = append(open, a.Taken)
		}
		out[id] = a
	}
	return out, open, nil
}

func entriesOf(root *os.Root, dir string) ([]string, error) {
	f, e := root.Open(dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	names, e := f.Readdirnames(-1)
	slices.Sort(names)
	return names, e
}
