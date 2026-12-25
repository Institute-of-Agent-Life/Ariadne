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
	"math"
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
	if e := egress.Plain(text); e != nil {
		return e
	}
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
		return &unchecked{doubt, "无法核验，不能确认检索式里没有它的记录原文。请把它的文件夹移出运行目录；要用它的结果，就改正清单或来源声明后重新运行，旧的仍要移出"}
	}
	for _, id := range runs.whole {
		c, e := b.catalog(id)
		if e != nil {
			return &unchecked{[]string{id}, "没有声明完整的记录栏位，无法核对检索式"}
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

// catalog reads the records of a run once, as long as its archive stays as it is.
func (b *Bench) catalog(id string) (*egress.Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	print, e := fingerprint(b.runs, id)
	if e != nil {
		return nil, e
	}
	if old := b.catalogs[id]; old.print == print {
		return old.records, nil
	}
	delete(b.catalogs, id)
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
		b.catalogs[id] = catalog{c, print}
	}
	return c, e
}

func binding(t library.Task) jobs.SearchBinding {
	x := jobs.SearchBinding{Library: t.Library, QuerySHA256: t.QuerySHA256, FiltersSHA256: t.FiltersSHA256, Disciplines: t.Disciplines, Egress: t.Egress}
	x.Study.ID, x.Study.Synthetic = t.Study.ID, jobs.KindOf(t.Study.Synthetic)
	return x
}

// state says how far a search came. A prepared one may still wait for the
// researcher.
func state(j *jobs.Job) string {
	switch {
	case j.Exec == "exited" && j.Receipt != nil && j.CostState != "settled":
		return library.Unsettled
	case j.Exec == "exited" && j.Receipt != nil:
		return library.Finished
	case j.Exec == "abandoned" || j.Exec == "exited" && j.Outcome == "blocked":
		return library.NotRun
	case j.Exec == "started":
		return library.Sent
	case j.Exec == "registered" || j.Exec == "reserved" || j.Exec == "intent":
		return library.Prepared
	case j.Exec == "exited":
		return library.Closed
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

func (l ledger) Register(ctx context.Context, t library.Task) (string, string, error) {
	b, task, e := l.bind(t)
	if e != nil {
		return "", "", e
	}
	j, e := l.s.PrepareSearch(ctx, b, task)
	if e != nil {
		return "", "", unsent(e)
	}
	// Another caller may have been first.
	if id, _, e := l.Find(t); e != nil || id != j.ID {
		return "", "", errors.Join(refs.ErrConflict, e)
	}
	if j.Waiting == "budget_confirm" {
		if j, e = l.s.QuoteSearch(j.ID, func() (int64, error) { return l.price(t.Library) }); e != nil {
			return "", "", e
		}
	}
	if j.Waiting == "budget_confirm" {
		price, _ := j.Asked()
		if agreed, ok, e := budget.Confirmed(l.s, j.ID); e != nil || !ok || agreed != price {
			return "", "", errors.Join(jobs.ErrBudget, e)
		}
		if j, e = l.s.ResumeSearch(j.ID); e != nil {
			return "", "", e
		}
	}
	if e = j.Parked(); e != nil {
		return "", "", e
	}
	return j.ID, state(j), nil
}

// price is what the database asks for one request now.
func (l ledger) price(database string) (int64, error) {
	a := l.adapters[database]
	if a == nil {
		return 0, &library.Refused{Reasons: []string{"out_of_scope"}}
	}
	n := a.Describe().Price
	if n < 0 {
		return 0, jobs.ErrUnverified
	}
	return n, nil
}

func (l ledger) Open(t library.Task) ([]string, error) {
	return l.s.OpenSearches(t.RequestID, binding(t))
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
	p, e := policy.Current(l.s, t.Study)
	if e != nil {
		return b, task, e
	}
	name := "search-" + hashed([]byte(t.RequestID))[:32]
	b = jobs.Binding{RequestID: t.RequestID, Kind: jobs.LibrarySearch, TaskID: name, Parent: t.Parent, StepKey: name, OriginStep: name,
		Executor: policy.Local(), PolicyVersion: p.Version, Args: args, ArgumentsSHA256: hashed(args)}
	task = jobs.Task{ID: name, Study: t.Study.ID, Synthetic: jobs.KindOf(t.Study.Synthetic), Goal: "检索文献", Channel: "local", By: "researcher"}
	if t.Parent != "" {
		parent, e := l.s.Get(t.Parent)
		if e != nil {
			return b, task, e
		}
		task = jobs.Task{} // what the file does not say stays unsaid
		if raw, e := l.root.ReadFile("tasks/" + parent.TaskID + "/task.json"); e != nil || json.Unmarshal(raw, &task) != nil {
			return b, task, errors.Join(jobs.ErrUnverified, e)
		}
		task = lineage.Identify(l.root, l.runs, task)
		study, e := task.Owner()
		if e == nil && study != t.Study {
			e = jobs.ErrConflict // an assistant asks for its own study only
		}
		if e != nil {
			return b, task, e
		}
		b.TaskID, b.Executor = parent.TaskID, parent.Executor
	}
	b.GrantIDs = p.Given(b.Executor, "search_library")
	return b, task, nil
}

// unsent is what a caller hears who gave up before anything left.
func unsent(e error) error {
	if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
		return errors.Join(errNotSent, e)
	}
	return e
}

func (l ledger) Send(ctx context.Context, job string) (func(), error) {
	release, e := l.s.SendSearch(ctx, job, l.ready)
	return release, unsent(e)
}

// ready checks again what the guard and the registration went by. Another process
// may have changed the library, the runs or the databases since. The caller holds
// dispatch.lock, which comes before the locks of a study.
func (l ledger) ready(j *jobs.Job) error {
	o, e := l.left(j)
	if e != nil {
		return e
	}
	a := l.adapters[o.Query.Library]
	if a == nil || !slices.Contains(a.Describe().Disciplines, o.Query.Discipline) {
		return &library.Refused{Reasons: []string{"out_of_scope"}}
	}
	about := a.Describe()
	if about.Price < 0 {
		return jobs.ErrUnverified
	}
	if old, _ := j.Asked(); about.Price != old {
		j.Price = &about.Price
	}
	j.Records = about.Records
	return l.clean(o.Study, o.Query)
}

// left reads the record of what a job sends, and proves that it is about that job.
func (l ledger) left(j *jobs.Job) (outgoing, error) {
	x, e := j.Search()
	if e != nil {
		return outgoing{}, e
	}
	o, e := l.outgoing(x.Egress)
	if e != nil {
		return o, errors.Join(jobs.ErrUnverified, e)
	}
	query, e := refs.Digest(o.Query.Query)
	filters, bad := refs.Digest(o.Query.Filters)
	if e = errors.Join(e, bad); e != nil {
		return o, e
	}
	task := library.Task{RequestID: o.RequestID, Study: o.Study, Parent: o.Job, Library: o.Query.Library, QuerySHA256: query, FiltersSHA256: filters, Disciplines: []string{o.Query.Discipline}, Egress: o.ID}
	want := binding(task)
	want.Price = x.Price
	if o.RequestID != j.RequestID || o.Job != j.Parent || !same(x, want) {
		return o, jobs.ErrUnverified
	}
	return o, nil
}

// Hold says how the job stands once nobody else can work on it, or how it stands
// now while somebody does.
func (l ledger) Hold(job string) (func(), string, error) {
	release, e := l.s.HoldSearch(job)
	if e != nil {
		return nil, "", e
	}
	j, e := l.s.Get(job)
	if e != nil {
		if release != nil {
			release()
		}
		return nil, "", e
	}
	return release, state(j), nil
}

// Finish charges what the answer says it cost, or what the database asked for
// each request that it counted. If the answer says both and they differ, or
// neither, the cost stays open for the researcher.
func (l ledger) Finish(job string, r library.Receipt) (string, error) {
	j, e := l.s.Get(job)
	if e != nil {
		return "", e
	}
	price, ok := j.Asked()
	if !ok {
		return "", jobs.ErrUnverified
	}
	var amount *int64
	cost, stated := r.Usage["cost"]
	requests, counted := r.Usage["requests"]
	counts := requests >= 0 && (price == 0 || requests <= math.MaxInt64/price)
	switch {
	case stated && cost >= 0 && (!counted || counts && cost == requests*price):
		amount = &cost
	case !stated && counted && counts:
		amount = new(requests * price)
	}
	if e = l.s.FinishSearch(job, r.ResultsSHA256, r.ProviderRequestID, amount); e != nil {
		return "", e
	}
	if j, e = l.s.Get(job); e != nil {
		return "", e
	}
	return state(j), nil
}
func (l ledger) Lost(job string) error { return l.s.LoseSearch(job) }
func (l ledger) NotRun(job string, e library.LookupNotFound) (string, error) {
	j, err := l.s.Get(job)
	if err != nil {
		return "", err
	}
	x, err := j.Search()
	if err != nil || e.Adapter != x.Library || e.ClientToken != job || e.At.IsZero() || len(e.ResponseSHA256) != 64 {
		return "", errors.Join(jobs.ErrUnverified, err)
	}
	if j.Records != "" && j.Records == e.Records {
		if err = l.s.VoidSearch(job, e); err != nil {
			return "", err
		}
		if j, err = l.s.Get(job); err != nil {
			return "", err
		}
	}
	return state(j), nil
}

// ResolveJob closes a job with what the researcher found out. The stored results
// of a search come first: they say what it cost. Nobody else gets the search
// between the look at them and the end. The commands use it too.
func ResolveJob(root *os.Root, s *jobs.Store, id string, r jobs.Resolution) error {
	j, e := s.Get(id)
	if e != nil || j.Kind != jobs.LibrarySearch {
		return s.Resolve(id, r) // a registration that conflicted has no job
	}
	x, e := j.Search()
	if e != nil {
		return e
	}
	l := ledger{s: s}
	release, state, e := l.Hold(id)
	if e != nil {
		return e
	}
	if release == nil {
		return jobs.ErrConflict
	}
	defer release()
	search := library.Search{Store: &library.Store{Journal: &refs.Journal{Root: root}}, Ledger: l}
	if _, e = search.SettleHeld(x.Owner(), id, state); e != nil {
		return e
	}
	return s.ResolveHeld(id, r)
}

// open is a search whose outcome or cost is not known yet. If the record of what
// left does not belong to it, there is a problem and no query.
type open struct {
	library.Pending
	job     *jobs.Job
	problem error
}

// pending lists the open searches, with those that wait for the researcher. One
// with a damaged record says so and keeps none of the others from being listed.
func (l ledger) pending() ([]open, error) {
	list, e := l.s.Active()
	if e != nil {
		return nil, e
	}
	out := []open{}
	for _, j := range list {
		x, e := j.Search()
		if e != nil || state(j) == library.Prepared && j.Parked() == nil {
			continue
		}
		p := open{Pending: library.Pending{Job: j.ID, Study: x.Owner()}, job: j}
		if o, e := l.left(j); e != nil {
			p.problem = e
		} else {
			p.By, p.Query = o.by(), o.Query
		}
		out = append(out, p)
	}
	return out, nil
}

// Reconcile asks the databases what became of the searches that an earlier
// process left, and never sends one again.
func (b *Bench) Reconcile(ctx context.Context) error {
	s := b.Search()
	list, e := s.Ledger.(ledger).pending()
	for _, p := range list {
		if p.job.Parked() != nil {
			continue // it was never sent
		}
		if p.problem != nil {
			out, x := s.Settle(p.Study, p.Job)
			if x != nil || out.Record == nil {
				e = errors.Join(e, x, fmt.Errorf("检索 %s 的外发记录无法核验：%w", p.Job, p.problem))
			}
			continue
		}
		one, cancel := context.WithTimeout(ctx, time.Minute)
		_, x := s.Reconcile(one, p.Pending)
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
			if e = library.BeginArrivals(a.Taken); e != nil {
				return nil, open, e
			}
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
