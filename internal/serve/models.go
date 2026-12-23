package serve

import (
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

var modelRoutes = []route{
	{"GET", "dictionary/constructs", about((*visit).dictionary)},
	{"POST", "dictionary/constructs", change(drawn((*causal.Store).SaveConstruct))},
	{"GET", "dictionary/measures", func(c *visit) (any, error) { return c.objects("measure") }},
	{"POST", "dictionary/measures", change(drawn((*causal.Store).SaveMeasure))},
	{"POST", "dictionary/variables", change(drawn((*causal.Store).ImportVariable))},
	{"POST", "dictionary/preview-column", change((*visit).previewColumn)},
	{"GET", "models", func(c *visit) (any, error) { return c.objects("model") }},
	{"POST", "models", change(drawn((*causal.Store).CreateModel))},
	{"GET", "models/*", about((*visit).model)},
	{"POST", "models/*/preview", change((*visit).previewChange)},
	{"POST", "models/*/apply", change((*visit).applyChange)},
	{"POST", "models/*/layout", changeOne("id", drawn((*causal.Store).SaveLayout))},
	{"GET", "models/*/links", about((*visit).links)},
	{"POST", "models/*/links", changeOne("model", drawn((*causal.Store).AddLink))},
	{"GET", "models/*/equations", about((*visit).equations)},
	{"POST", "models/*/hit", change((*visit).hit)},
	{"GET", "forks", about((*visit).forks)},
	{"POST", "forks", change(drawn((*causal.Store).SaveOrder))},
	{"GET", "experiments", about((*visit).experiments)},
	{"POST", "experiments", change(drawn((*causal.Store).SaveExperiment))},
	{"POST", "experiments/*/sample", changeOne("id", drawn((*causal.Store).SetSample))},
	{"POST", "experiments/*/verdict", changeOne("id", drawn((*causal.Store).SetVerdict))},
	{"GET", "suggestions", about((*visit).suggestions)},
	{"POST", "suggestions/*/preview", changeOne("id", (*visit).previewSuggestion)},
	{"POST", "suggestions/*/adopt", changeOne("id", (*visit).adoptSuggestion)},
	{"POST", "suggestions/*/reject", changeOne("id", (*visit).rejectSuggestion)},
}

func drawn[Q, V any](f func(*causal.Store, refs.Study, refs.Actor, Q) (V, error)) func(*visit, refs.Study, Q) (any, error) {
	return func(c *visit, study refs.Study, q Q) (any, error) {
		return f(c.bench.Models, study, refs.Researcher(), q)
	}
}

// dictionary lists the constructs, or shows the one that the query names.
func (c *visit) dictionary(study refs.Study) (any, error) {
	if q := c.r.URL.Query(); q.Get("id") != "" {
		found, e := c.bench.wanted(study, "construct", q)
		if e != nil {
			return nil, e
		}
		if q.Get("version") != "" {
			x, e := c.bench.Models.Entry(found[0].Ref)
			return map[string]any{"constructs": []causal.Entry{x}}, e
		}
	} else if e := c.whole(); e != nil {
		return nil, e
	}
	list, e := c.bench.Models.Dictionary(study)
	if id := c.r.URL.Query().Get("id"); id != "" {
		list = slices.DeleteFunc(list, func(x causal.Entry) bool { return x.Ref.ID != id })
	}
	if list == nil {
		list = []causal.Entry{}
	}
	return map[string]any{"constructs": list}, e
}

type columnRequest struct {
	Run    refs.Ref `json:"run"`
	File   string   `json:"file"`
	Column string   `json:"column"`
}

func (c *visit) previewColumn(study refs.Study, q columnRequest) (any, error) {
	return c.bench.Models.PreviewColumn(study, q.Run, q.File, q.Column)
}

// ModelView is a version of a model as it reads today.
type ModelView struct {
	Ref    refs.Ref `json:"ref"`
	Latest int      `json:"latest"`
	causal.Reading
	Layout *refs.Object `json:"layout"`
}

// Model reads the latest version of a model, or the one asked for.
func (b *Bench) Model(study refs.Study, id string, version int) (v ModelView, e error) {
	e = b.look(study, func(r *library.Reader) error {
		o, e := r.Latest("model", id)
		if e != nil {
			return e
		}
		v.Latest = o.Ref.Version
		if version > 0 {
			if o, e = r.Version("model", id, version); e != nil {
				return e
			}
		}
		v.Ref = o.Ref
		if o, e = r.Latest("layout", id); e == nil {
			v.Layout = &o
		} else if errors.Is(e, refs.ErrNotFound) {
			return nil
		}
		return e
	})
	if e == nil {
		v.Reading, e = b.Models.Read(study, v.Ref)
	}
	return v, e
}

func (c *visit) model(study refs.Study) (any, error) {
	n, e := number(c.r.URL.Query().Get("version"))
	if e != nil {
		return nil, e
	}
	return c.bench.Model(study, c.id, n)
}

func (c *visit) equations(study refs.Study) (any, error) {
	v, e := c.model(study)
	if e != nil {
		return nil, e
	}
	m := v.(ModelView)
	return map[string]any{"ref": m.Ref, "equations": m.Equations, "estimand": m.Estimand, "cells": m.Cells, "checks": m.Checks}, nil
}

func (c *visit) previewChange(study refs.Study, q causal.PreviewRequest) (any, error) {
	return c.bench.Models.Preview(study, c.id, q)
}

// applied says in words why a run cannot be proposed again. The model stays as
// it was changed.
type applied struct {
	refs.Result
	Notes []string `json:"notes"`
}

func (c *visit) applyChange(study refs.Study, q causal.ChangeRequest) (any, error) {
	r, e := c.bench.Models.Change(study, refs.Researcher(), c.id, q)
	return applied{r, Notes(r)}, e
}

// Notes explains the proposals that were not made.
func Notes(r refs.Result) []string {
	out := []string{}
	for _, p := range r.Proposals {
		if p.Reason != "" {
			out = append(out, "重算提案未建立："+reason(p.Reason))
		}
	}
	return out
}

func (c *visit) links(study refs.Study) (any, error) {
	if e := c.whole(); e != nil {
		return nil, e
	}
	list, e := c.bench.Models.Links(study, c.id)
	return map[string]any{"links": list}, e
}

type hitRequest struct {
	Version   int                     `json:"version"`
	At        causal.Point            `json:"at"`
	Threshold float64                 `json:"threshold"`
	Positions map[string]causal.Point `json:"positions"` // while they are not saved
}

func (c *visit) hit(study refs.Study, q hitRequest) (any, error) {
	if q.Version < 0 || q.Threshold <= 0 {
		return nil, lineage.ErrBadRequest
	}
	v, e := c.bench.Model(study, c.id, q.Version)
	if e != nil {
		return nil, e
	}
	places := causal.Layout{Positions: q.Positions}
	if q.Positions == nil && v.Layout != nil {
		if places, e = refs.Read[causal.Layout](*v.Layout); e != nil {
			return nil, e
		}
	}
	return causal.Hit(v.Model, places, q.At, q.Threshold), nil
}

// ForkView has the branches of a fork next to what can be said about each.
type ForkView struct {
	refs.Object
	Judgments []causal.Judgment `json:"judgments"`
}

func (b *Bench) Forks(study refs.Study, q map[string][]string) ([]ForkView, error) {
	out := []ForkView{}
	list, e := b.wanted(study, "fork", q)
	for _, o := range list {
		j, e := b.Models.JudgeFork(o.Ref)
		if e != nil {
			return nil, e
		}
		out = append(out, ForkView{o, j})
	}
	return out, e
}

func (c *visit) forks(study refs.Study) (any, error) {
	list, e := c.bench.Forks(study, c.r.URL.Query())
	return map[string]any{"forks": list}, e
}

func (b *Bench) Drafts(study refs.Study, q map[string][]string) ([]causal.Draft, error) {
	out := []causal.Draft{}
	list, e := b.wanted(study, "experiment", q)
	for _, o := range list {
		d, e := b.Models.Draft(o.Ref)
		if e != nil {
			return nil, e
		}
		out = append(out, d)
	}
	return out, e
}

func (c *visit) experiments(study refs.Study) (any, error) {
	list, e := c.bench.Drafts(study, c.r.URL.Query())
	return map[string]any{"experiments": list}, e
}

func (c *visit) suggestions(study refs.Study) (any, error) {
	if e := c.whole(); e != nil {
		return nil, e
	}
	list, e := c.bench.Suggestions.List(study)
	if e != nil {
		return nil, e
	}
	if list == nil {
		list = []suggest.Listed{}
	}
	board, e := c.bench.Suggestions.Board(study)
	if e != nil {
		return nil, e
	}
	out := map[string]any{"suggestions": list, "board": board}
	return out, c.quotes(study, out)
}

func (c *visit) previewSuggestion(study refs.Study, q suggest.Choice) (any, error) {
	p, e := c.bench.Suggestions.Preview(study, q)
	if e != nil {
		return nil, e
	}
	return p, c.quotes(study, p)
}

// quotes writes down the results in what an assistant suggested.
func (c *visit) quotes(study refs.Study, v any) error {
	return c.bench.Shown.NoteReply("task", study.ID, v)
}

func (c *visit) adoptSuggestion(study refs.Study, q suggest.AdoptRequest) (any, error) {
	r, e := c.bench.Suggestions.Adopt(study, refs.Researcher(), q)
	if now := (*suggest.Changed)(nil); errors.As(e, &now) {
		if bad := c.quotes(study, now); bad != nil {
			return nil, bad
		}
	}
	return applied{r, Notes(r)}, e
}

func (c *visit) rejectSuggestion(study refs.Study, q suggest.RejectRequest) (any, error) {
	return c.bench.Suggestions.Reject(study, refs.Researcher(), q)
}
