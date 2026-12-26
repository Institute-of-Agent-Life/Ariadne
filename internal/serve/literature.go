package serve

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Every write below is the researcher's: these routes need the token of the
// window. The stores keep the answer to each request id themselves.
var libraryRoutes = []route{
	{"GET", "starts", (*visit).starts},
	{"POST", "starts", change(func(c *visit, study refs.Study, q library.StartRequest) (any, error) {
		return c.bench.Begin(study, refs.Researcher(), q)
	})},
	{"POST", "starts/*/files", change((*visit).addFiles)},
	{"GET", "ideas", (*visit).ideas},
	{"POST", "ideas", change(stored((*library.Store).SaveIdea))},
	{"GET", "directions", (*visit).directions},
	{"POST", "directions", change(stored((*library.Store).SaveDirection))},
	{"POST", "directions/*/evidence", changeOne("id", stored((*library.Store).AddEvidence))},
	{"POST", "library/uploads", change((*visit).startUpload)},
	{"POST", "library/uploads/*/chunks", (*visit).addChunk},
	{"POST", "library/uploads/*/finish", (*visit).finishUpload},
	{"GET", "library/sources", (*visit).sources},
	{"POST", "library/sources", change(stored((*library.Store).AddSource))},
	{"POST", "library/sources/*/status", changeOne("id", stored((*library.Store).SetStatus))},
	{"GET", "library/sources/*/changes", (*visit).editions},
	{"GET", "library/sources/*/pages/*", about((*visit).page)},
	{"GET", "library/passages", (*visit).passages},
	{"POST", "library/passages", change(stored((*library.Store).AddPassage))},
	{"GET", "library/passages/*/numbers", (*visit).numbers},
	{"GET", "library/claims", (*visit).claims},
	{"POST", "library/claims", change(stored((*library.Store).AddClaim))},
	{"POST", "library/claims/*/adopt", changeOne("id", stored((*library.Store).AdoptClaim))},
	{"POST", "library/claims/*/measurable", changeOne("id", stored((*library.Store).SetMeasurable))},
	{"GET", "library/alignments", func(c *visit) (any, error) { return c.objects("alignment") }},
	{"POST", "library/alignments", change(stored((*library.Store).SaveAlignment))},
	{"GET", "library/reviews", (*visit).reviews},
	{"POST", "library/reviews", change(stored((*library.Store).Settle))},
	{"GET", "library/databases", about((*visit).databases)},
	{"GET", "library/searches", about((*visit).searches)},
	{"POST", "library/searches", change((*visit).search)},
	{"POST", "library/searches/*/screening", changeOne("id", stored((*library.Store).SaveScreening))},
	{"GET", "research-decisions", (*visit).decisions},
}

// change reads a write. The study stands beside what the store is asked for.
func change[T any](f func(*visit, refs.Study, T) (any, error)) func(*visit) (any, error) {
	return changeOne("", f)
}

// changeOne also hands on the id in the path, as the member of that name.
func changeOne[T any](member string, f func(*visit, refs.Study, T) (any, error)) func(*visit) (any, error) {
	return func(c *visit) (any, error) { return changed(c, member, f) }
}

func changed[T any](c *visit, member string, f func(*visit, refs.Study, T) (any, error)) (any, error) {
	// Looked at as a whole first, so that no member is lost when it is taken apart.
	if e := refs.Reserved(c.body, nil); e != nil {
		return nil, e
	}
	var parts map[string]json.RawMessage
	var study refs.Study
	if json.Unmarshal(c.body, &parts) != nil {
		return nil, lineage.ErrBadRequest
	}
	if refs.Parse(parts["study"], &study) != nil || study.ID == "" {
		return nil, errWhoseStudy
	}
	delete(parts, "study")
	if member != "" {
		if parts[member] != nil {
			return nil, lineage.ErrBadRequest
		}
		parts[member], _ = json.Marshal(c.id)
	}
	raw, e := json.Marshal(parts)
	if e != nil {
		return nil, e
	}
	var q T
	if e = refs.Parse(raw, &q); e != nil {
		return nil, e
	}
	return f(c, study, q)
}

func stored[Q, V any](f func(*library.Store, refs.Study, refs.Actor, Q) (V, error)) func(*visit, refs.Study, Q) (any, error) {
	return func(c *visit, study refs.Study, q Q) (any, error) {
		return f(c.bench.Library, study, refs.Researcher(), q)
	}
}

// study says which study is asked about. A synthetic one may have the name of a
// real one, so nobody has to guess.
func (c *visit) study() (s refs.Study, e error) {
	q := c.r.URL.Query()
	s = refs.Study{ID: q.Get("study"), Synthetic: q.Get("synthetic") == "true"}
	if len(q["study"]) != 1 || s.ID == "" || len(q["synthetic"]) != 1 || !s.Synthetic && q.Get("synthetic") != "false" {
		e = lineage.ErrBadRequest
	}
	return s, e
}

func about(f func(*visit, refs.Study) (any, error)) func(*visit) (any, error) {
	return func(c *visit) (any, error) {
		study, e := c.study()
		if e != nil {
			return nil, e
		}
		return f(c, study)
	}
}

// look reads the study of a request with everything held still.
func (c *visit) look(f func(*library.Reader) error) error {
	study, e := c.study()
	if e != nil {
		return e
	}
	return c.bench.look(study, f)
}

func (b *Bench) look(study refs.Study, f func(*library.Reader) error) error {
	return b.Journal.Read(study, []refs.Lock{refs.Library, refs.Models}, func(v *refs.View) error { return f(b.Library.At(v)) })
}

func number(text string) (int, error) {
	if text == "" {
		return 0, nil
	}
	n, e := strconv.Atoi(text)
	if e != nil || n < 1 {
		return 0, lineage.ErrBadRequest
	}
	return n, nil
}

// whole refuses to answer about one object, or one version, with a list of all.
func (c *visit) whole() error {
	if q := c.r.URL.Query(); q.Get("id") != "" || q.Get("version") != "" {
		return lineage.ErrBadRequest
	}
	return nil
}

// version finds the version that a query asks for, or the latest one.
func version(r *library.Reader, kind, id, wanted string) (refs.Object, error) {
	n, e := number(wanted)
	if e != nil {
		return refs.Object{}, e
	}
	if n > 0 {
		return r.Version(kind, id, n)
	}
	return r.Latest(kind, id)
}

// wanted finds the latest version of each object of a kind, or the one that the
// query names. A version of no object in particular is no question.
func wanted(r *library.Reader, kind string, q url.Values) ([]refs.Object, error) {
	if id := q.Get("id"); id != "" {
		o, e := version(r, kind, id, q.Get("version"))
		if e != nil {
			return nil, e
		}
		return []refs.Object{o}, nil
	}
	if q.Get("version") != "" {
		return nil, lineage.ErrBadRequest
	}
	ids, e := r.IDs(kind)
	if e != nil {
		return nil, e
	}
	out := []refs.Object{}
	for _, id := range ids {
		o, e := r.Latest(kind, id)
		if e != nil {
			return nil, e
		}
		out = append(out, o)
	}
	return out, nil
}

func (b *Bench) wanted(study refs.Study, kind string, q url.Values) (list []refs.Object, e error) {
	e = b.look(study, func(r *library.Reader) (e error) {
		list, e = wanted(r, kind, q)
		return e
	})
	return list, e
}

// unread is what a list has to leave out, and why.
type unread struct {
	Study   *refs.Study `json:"study,omitempty"`
	ID      string      `json:"id,omitempty"`
	Code    string      `json:"code"`
	Message string      `json:"message"`
}

const damagedText = "记录或它引用的内容损坏，或无法读取"

func leftOut(e error) unread {
	_, code := status(e)
	text := describe(e)
	switch code {
	case "internal":
		text = damagedText
	case "not_found":
		text = "记录或它引用的内容缺失"
	}
	return unread{Code: code, Message: text}
}

// unsure says that a list may not have all there is.
func unsure(r *library.Reader) []unread {
	if !r.Unsure() {
		return nil
	}
	return []unread{{Code: "damaged", Message: "写入记录缺失或损坏，无法核对这里是否齐全、有没有被改动过"}}
}

func lostOne(id string, e error) unread {
	u := leftOut(e)
	u.ID = id
	return u
}

// each adds what the core can say now about every object that is wanted. In a list
// of all, one that cannot be read is named apart from the others.
func each[T any](c *visit, kind string, f func(*library.Reader, refs.Object) (T, error)) ([]T, []unread, error) {
	out, left := []T{}, []unread{}
	e := c.look(func(r *library.Reader) error {
		show := func(o refs.Object) (x T, e error) {
			if e = library.Whole(o); e != nil {
				return x, e
			}
			return f(r, o)
		}
		if c.whole() != nil {
			list, e := wanted(r, kind, c.r.URL.Query())
			if e != nil {
				return e
			}
			x, e := show(list[0])
			out = append(out, x)
			return e
		}
		ids, e := r.IDs(kind)
		for _, id := range ids {
			var x T
			o, e := r.Latest(kind, id)
			if e == nil {
				x, e = show(o)
			}
			if e != nil {
				left = append(left, lostOne(id, e))
				continue
			}
			out = append(out, x)
		}
		left = append(left, unsure(r)...)
		return e
	})
	return out, left, e
}

func (c *visit) objects(kind string) (any, error) {
	list, left, e := each(c, kind, func(_ *library.Reader, o refs.Object) (refs.Object, error) { return o, nil })
	return map[string]any{"objects": list, "unread": left}, e
}

func (c *visit) starts() (any, error) {
	if c.r.URL.Query().Has("study") {
		return c.objects("start")
	}
	if e := c.whole(); e != nil {
		return nil, e
	}
	all, lost, e := c.bench.Library.Starts()
	if e != nil {
		return nil, e
	}
	list, left := []library.Listed{}, []unread{}
	for _, x := range all {
		if _, bad := c.bench.Shown.Said("task", Whole(x.Study), x, nil); bad != nil {
			lost = append(lost, library.Unlisted{Study: x.Study, Err: bad})
		} else {
			list = append(list, x)
		}
	}
	for _, x := range lost {
		u := leftOut(x.Err)
		u.Study = &x.Study
		left = append(left, u)
	}
	return map[string]any{"studies": list, "unread": left}, nil
}

func (c *visit) addFiles(study refs.Study, q library.FilesRequest) (any, error) {
	if study.ID != c.id {
		return nil, lineage.ErrBadRequest
	}
	return c.bench.BeginWithFiles(study, refs.Researcher(), q)
}

type directionView struct {
	refs.Object
	Outlook library.Outlook `json:"outlook"`
}

func (c *visit) directions() (any, error) {
	list, left, e := each(c, "direction", func(r *library.Reader, o refs.Object) (x directionView, e error) {
		x.Object = o
		d, e := refs.Read[library.Direction](o)
		if e == nil {
			x.Outlook, e = r.Outlook(d)
		}
		return x, e
	})
	return map[string]any{"directions": list, "unread": left}, e
}

type sourceView struct {
	refs.Object
	Status []json.RawMessage `json:"status"` // every correction, with what it touched
	// Standing is what came of them all for this version.
	Standing library.Condition `json:"standing"`
}

// works counts the sources, or gives nothing if any of them, or what was said about
// it since, cannot be read. Nobody could check such a count against the list.
func works(r *library.Reader) *library.Works {
	list, e := wanted(r, "source", nil)
	if e != nil || slices.ContainsFunc(list, func(o refs.Object) bool {
		_, e := r.Corrections(o.Ref.ID)
		return e != nil || library.Whole(o) != nil
	}) {
		return nil
	}
	w, e := r.Works()
	if e != nil || r.Unsure() {
		return nil
	}
	return &w
}

func (c *visit) sources() (any, error) {
	var count *library.Works
	counted := false
	list, left, e := each(c, "source", func(r *library.Reader, o refs.Object) (x sourceView, e error) {
		x.Object = o
		if _, e = refs.Read[library.Source](o); e != nil {
			return x, e
		}
		if !counted {
			count, counted = works(r), true
		}
		x.Status, e = r.Corrections(o.Ref.ID)
		x.Status = slices.Concat([]json.RawMessage{}, x.Status)
		if e == nil {
			x.Standing, e = r.Condition(o.Ref)
		}
		return x, e
	})
	if len(list)+len(left) == 0 {
		count = &library.Works{}
	}
	return map[string]any{"sources": list, "works": count, "unread": left}, e
}

// editions compares a source with an earlier one, such as its preprint.
func (c *visit) editions() (any, error) {
	var out library.Changes
	q := c.r.URL.Query()
	from := q.Get("from")
	if from == "" {
		return nil, lineage.ErrBadRequest
	}
	e := c.look(func(r *library.Reader) error {
		old, e := version(r, "source", from, q.Get("from_version"))
		if e != nil {
			return e
		}
		now, e := version(r, "source", c.id, q.Get("version"))
		if e == nil {
			out, e = r.Changes(old.Ref, now.Ref)
		}
		return e
	})
	return out, e
}

func (c *visit) page(study refs.Study) (any, error) {
	n, e := strconv.Atoi(c.id)
	if e != nil {
		return nil, lineage.ErrBadRequest
	}
	var file library.File
	e = c.look(func(r *library.Reader) error {
		o, e := version(r, "source", strings.Split(c.path, "/")[2], c.r.URL.Query().Get("version"))
		if e != nil {
			return e
		}
		s, e := r.Source(o.Ref)
		file = s.File
		return e
	})
	if e != nil {
		return nil, e
	}
	switch c.r.URL.Query().Get("part") {
	case "image":
		png, e := c.bench.Library.Image(study, file, n)
		return map[string]any{"png": png}, e
	case "text":
		t, e := c.bench.Library.Reading(study, file)
		if errors.Is(e, refs.ErrNotFound) {
			e = refs.ErrDamaged // no source is stored without its text
		}
		if e != nil {
			return nil, e
		}
		if n < 1 || n > len(t.Pages) {
			return nil, refs.ErrNotFound
		}
		return map[string]any{"page": t.Pages[n-1], "pages": len(t.Pages), "cells": t.Cells}, nil
	}
	return nil, lineage.ErrBadRequest
}

type passageView struct {
	refs.Object
	Usable library.Verdict `json:"usable"`
}

func (c *visit) passages() (any, error) {
	list, left, e := each(c, "passage", func(r *library.Reader, o refs.Object) (x passageView, e error) {
		x.Object = o
		x.Usable, e = r.Admissible(o.Ref, "", library.Parts{})
		return x, e
	})
	return map[string]any{"passages": list, "unread": left}, e
}

// numbers lists what a statistic can be taken from in one passage.
func (c *visit) numbers() (any, error) {
	var out library.Figures
	e := c.look(func(r *library.Reader) error {
		o, e := version(r, "passage", c.id, c.r.URL.Query().Get("version"))
		if e == nil {
			out, e = r.Figures(o.Ref)
		}
		return e
	})
	return out, e
}

type claimView struct {
	refs.Object
	Direction string `json:"direction"`
	// Missing is what stands between the claim and its adoption, and Usable
	// whether all of it may serve as evidence now.
	Missing []string        `json:"missing"`
	Usable  library.Verdict `json:"usable"`
}

func (c *visit) claims() (any, error) {
	list, left, e := each(c, "claim", func(r *library.Reader, o refs.Object) (x claimView, e error) {
		x.Object = o
		claim, e := refs.Read[library.Claim](o)
		if e != nil {
			return x, e
		}
		x.Direction = claim.Direction()
		if x.Missing, e = r.Unadoptable(claim); e != nil {
			return x, e
		}
		var all library.Parts
		for i := range claim.Passages {
			all.Passages = append(all.Passages, i)
		}
		for i := range claim.Statistics {
			all.Statistics = append(all.Statistics, i)
		}
		x.Usable, e = r.Admissible(o.Ref, "background", all)
		return x, e
	})
	return map[string]any{"claims": list, "unread": left}, e
}

// dueView is a claim that waits for a review, and why it cannot be reviewed now if
// that is so.
type dueView struct {
	library.Due
	Problem string `json:"problem"`
}

// reviews also says what may be kept of each claim that waits. By a log that is not
// whole nobody can tell, and then due is null.
func (c *visit) reviews() (any, error) {
	if e := c.whole(); e != nil {
		return nil, e
	}
	list, left := []library.ReviewLine{}, []unread{}
	var due []dueView
	e := c.look(func(r *library.Reader) error {
		got, lost, e := r.LegibleReviews()
		list = append(list, got...)
		for _, n := range lost {
			left = append(left, lostOne(strconv.Itoa(n), refs.ErrDamaged))
		}
		if e != nil || len(lost) > 0 {
			return e
		}
		open, bad, e := r.Due()
		due = []dueView{}
		for i, x := range open {
			v := dueView{Due: x}
			if bad[i] != nil {
				v.Problem = leftOut(bad[i]).Message
			}
			due = append(due, v)
		}
		return e
	})
	return map[string]any{"reviews": list, "due": due, "unread": left}, e
}

func (c *visit) decisions() (any, error) {
	if e := c.whole(); e != nil {
		return nil, e
	}
	study, e := c.study()
	if e != nil {
		return nil, e
	}
	list, left := []refs.Decided{}, []unread{}
	// They are about objects under any of the locks.
	e = c.bench.Journal.Read(study, refs.Everything(), func(v *refs.View) error {
		ids, e := v.IDs("research_decision")
		for _, id := range ids {
			o, e := v.Latest("research_decision", id)
			var d refs.Decision
			if e == nil {
				d, e = refs.ReadDecision(o)
			}
			if e != nil {
				left = append(left, lostOne(id, e))
				continue
			}
			list = append(list, refs.Decided{Ref: o.Ref, Decision: d})
		}
		return e
	})
	slices.SortStableFunc(list, func(a, b refs.Decided) int { return a.At.Compare(b.At) })
	return map[string]any{"decisions": list, "unread": left}, e
}

var errNotSent = errors.New("检索已取消，没有送出")

// Ask runs a search of the researcher. If the answer to an earlier try was lost,
// or whoever sent it is gone, the database is asked what became of that one.
// Nothing is sent again.
func (b *Bench) Ask(ctx context.Context, study refs.Study, q library.SearchRequest) (library.Outcome, error) {
	if ctx.Err() != nil {
		return library.Outcome{}, errNotSent // before anything is registered
	}
	s := b.Search()
	before, e := b.d.Jobs().Searched(q.RequestID)
	if e != nil {
		return library.Outcome{}, e
	}
	out, e := s.Run(ctx, study, refs.Researcher(), q)
	if e != nil || before == nil || !slices.Contains([]string{library.Unverified, library.Sent, library.Unsettled}, out.State) {
		return out, e
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return s.Reconcile(ctx, library.Pending{Job: out.Job, Study: study, By: refs.Researcher(), Query: q.Query})
}

// search goes on when the window closes: what was sent is paid for.
func (c *visit) search(study refs.Study, q library.SearchRequest) (any, error) {
	return c.bench.Ask(c.ending, study, q)
}

// SearchView is a finished search, or one whose outcome is still open.
type SearchView struct {
	Job       string          `json:"job"`
	State     string          `json:"state"`
	Query     library.Query   `json:"query"`
	Record    *library.Record `json:"record"`
	Labels    []string        `json:"labels"` // how much there is of each result
	Empty     string          `json:"empty"`
	Screening *refs.Object    `json:"screening"`
	// Problem says why nobody can tell what an open search asked for.
	Problem string `json:"problem"`
	// RequestID goes on with an open search that the researcher asked for.
	RequestID string `json:"request_id"`
	// Asks is the price that a search waits for the researcher to accept. Agreed is
	// the one that they accepted, for a search that was not sent since.
	Asks   *int64 `json:"asks"`
	Agreed *int64 `json:"agreed"`
}

// database is one that can be asked, and what a researcher needs to know before.
type database struct {
	library.Describe
	Allowed []string `json:"allowed"` // the disciplines that are granted now
}

// Databases lists what a study can ask. The scripts answer only synthetic ones.
func (b *Bench) Databases(study refs.Study) ([]database, error) {
	p, e := policy.Current(b.d.Jobs(), study)
	if e != nil {
		return nil, e
	}
	list := []database{}
	for _, id := range slices.Sorted(maps.Keys(b.adapters)) {
		a := b.adapters[id]
		if _, scripted := a.(*library.Scripted); scripted && !study.Synthetic {
			continue
		}
		d := database{a.Describe(), []string{}}
		for _, x := range d.Disciplines {
			if p.MaySearch(binding(library.Task{Study: study, Library: id, Disciplines: []string{x}})) {
				d.Allowed = append(d.Allowed, x)
			}
		}
		list = append(list, d)
	}
	return list, nil
}

func (c *visit) databases(study refs.Study) (any, error) {
	list, e := c.bench.Databases(study)
	return map[string]any{"databases": list, "executor": policy.Local()}, e
}

// recorded shows the kept results of a search and what the researcher made of them.
func recorded(r *library.Reader, id string) (v SearchView, e error) {
	o, e := r.Latest("search", id)
	if e != nil {
		return v, e
	}
	rec, e := library.ReadRecord(o)
	if e != nil {
		return v, e
	}
	v = SearchView{Job: id, State: library.Finished, Query: rec.Query, Record: &rec, Labels: []string{}, Empty: rec.Empty()}
	for _, x := range rec.Results {
		v.Labels = append(v.Labels, x.Label())
	}
	x, e := r.Latest("screening", id)
	if errors.Is(e, refs.ErrNotFound) {
		return v, nil
	}
	if e == nil {
		e = rec.Screening(x)
	}
	v.Screening = &x
	return v, e
}

// Searches also names what it has to leave out. A search is listed as long as it
// is open, whether its record can be read or not.
func (b *Bench) Searches(study refs.Study) ([]SearchView, []unread, error) {
	out, left := []SearchView{}, []unread{}
	e := b.look(study, func(r *library.Reader) error {
		ids, e := r.IDs("search")
		for _, id := range ids {
			if v, e := recorded(r, id); e != nil {
				left = append(left, lostOne(id, e))
			} else {
				out = append(out, v)
			}
		}
		left = append(left, unsure(r)...)
		return e
	})
	if e != nil {
		return nil, nil, e
	}
	list, e := ledger{b, b.d.Jobs()}.pending()
	if e != nil {
		// The jobs of this folder are read as a whole. Any search may be missing.
		left = append(left, leftOut(e))
	}
	for _, p := range list {
		if p.Study != study {
			continue
		}
		v := SearchView{Job: p.Job, State: state(p.job), Query: p.Query, Labels: []string{}}
		if p.job.Parent == "" {
			v.RequestID = p.job.RequestID
		}
		if price, ok := p.job.Asked(); ok && p.job.Waiting == "budget_confirm" {
			switch agreed, ok, e := budget.Confirmed(b.d.Jobs(), p.Job); {
			case e != nil:
				v.Problem = "费用的确认记录损坏或无法读取，不知道是否已经同意"
			case ok && agreed == price:
				v.Agreed = &price
			default:
				v.Asks = &price
			}
		}
		if i := slices.IndexFunc(out, func(x SearchView) bool { return x.Job == p.Job }); i >= 0 {
			// The results are here, whatever is still to be settled.
			if v.State != library.Finished {
				out[i].State, out[i].RequestID = library.Unsettled, v.RequestID
			}
			continue
		}
		switch {
		case p.problem != nil:
			v.Query.Filters = map[string]string{}
			v.Problem = "外发记录缺失、损坏或与工作不符，无法核对这次检索"
		case v.State == library.Sent && b.adapters[p.Query.Library] == nil:
			v.State = library.AwaitingAdapter
		}
		out = append(out, v)
	}
	return out, left, nil
}

func (c *visit) searches(study refs.Study) (any, error) {
	q := c.r.URL.Query()
	if q.Get("version") != "" {
		return nil, lineage.ErrBadRequest // a search has none
	}
	list, left, e := c.bench.Searches(study)
	if id := q.Get("id"); id != "" && e == nil {
		list = slices.DeleteFunc(list, func(x SearchView) bool { return x.Job != id })
		left = slices.DeleteFunc(left, func(x unread) bool { return x.ID != "" && x.ID != id })
		if len(list) == 0 && len(left) == 0 {
			e = refs.ErrNotFound
		} else if len(list) == 0 {
			return nil, refs.ErrDamaged
		}
	}
	return map[string]any{"searches": list, "unread": left}, e
}
