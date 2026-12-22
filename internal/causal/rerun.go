package causal

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Mapping aligns an equation with the terms of a run. The names are those that
// the run uses.
type Mapping struct {
	Equation     string       `json:"equation"`
	Outcome      Factor       `json:"outcome"`
	Terms        []MappedTerm `json:"terms"`
	FixedEffects []string     `json:"fixed_effects"`
	Lever        *LeverValue  `json:"lever"`
}

type MappedTerm struct {
	Elements []string `json:"elements"`
	Term     string   `json:"term"`
	Factors  []Factor `json:"factors"`
}

// LeverValue is one of the specifications that a run could be repeated with.
type LeverValue struct {
	Lever string `json:"lever"`
	Flag  string `json:"flag"`
	Old   string `json:"old"`
	Value string `json:"value"`
}

func (m Mapping) names() []string {
	out := []string{}
	for _, t := range m.Terms {
		out = append(out, t.Term)
	}
	slices.Sort(out)
	return out
}

// mapping refuses two terms that would be the same one in the run. An equation
// has no fixed effects of its own: they come from what it is to be run with.
func (r *Run) mapping(e Equation) (Mapping, error) {
	m := Mapping{Equation: e.Outcome.Node, Outcome: r.named(e.Outcome), Terms: []MappedTerm{}, FixedEffects: []string{}}
	for _, t := range e.Terms {
		x := MappedTerm{Elements: t.Elements, Term: r.term(t)}
		for _, f := range t.Factors {
			x.Factors = append(x.Factors, r.named(f))
		}
		if slices.ContainsFunc(m.Terms, func(o MappedTerm) bool { return o.Term == x.Term }) {
			return m, refuse("duplicate_term")
		}
		m.Terms = append(m.Terms, x)
	}
	return m, nil
}

func (r *Run) named(f Factor) Factor {
	if r.holds(f.column) {
		f.Name = r.nameOf(*f.column)
	}
	return f
}

// term is what the run calls a term.
func (r *Run) term(t Term) string {
	names := []string{}
	for _, f := range t.Factors {
		names = append(names, r.named(f).Name)
	}
	return canonical(strings.Join(names, ":"))
}

// explains says whether a run estimates the outcome of an equation.
func (r *Run) explains(e Equation) bool {
	y := r.named(e.Outcome)
	return r.Estimate != nil && r.same(y) == Yes && y.Name == r.Estimate.Settings.Outcome
}

// reported is the term of an equation whose coefficient the run was made to
// report. One of the same name that reads something else is not.
func (r *Run) reported(e Equation) *Term {
	for i, t := range e.Terms {
		if r.term(t) == r.Target && !slices.ContainsFunc(t.Factors, func(f Factor) bool { return r.same(r.named(f)) == No }) {
			return &e.Terms[i]
		}
	}
	return nil
}

// States of a run that could be repeated for a changed equation.
const (
	NotExecutable = "not_executable"
	TargetRemoved = "target_removed"
	NoChange      = "no_change"
	Ready         = "ready"
	SpecGap       = "spec_gap"
)

type Gap struct {
	Missing []string `json:"missing_terms"`
	Extra   []string `json:"extra_terms"`
	Need    string   `json:"need"`
}

type Option struct {
	ID      string     `json:"id"`
	Mapping Mapping    `json:"mapping"`
	Lever   LeverValue `json:"lever"`
	Terms   []string   `json:"terms"`
	Argv    struct {
		Before []string `json:"before"`
		After  []string `json:"after"`
	} `json:"argv_diff"`
}

// Rerun says how a run could follow the changed model. Only Ready has options,
// and only an option can become a proposal.
type Rerun struct {
	Run      refs.Ref `json:"run"`
	Equation string   `json:"equation"`
	State    string   `json:"state"`
	Reasons  []string `json:"reasons"`
	// Estimable judges the changed equation on the data of this run.
	Estimable *Estimable `json:"estimable"`
	Options   []Option   `json:"options"`
	Gap       *Gap       `json:"gap"`
	// The proposal checks these digests again before it is made.
	LeversSHA256 string `json:"levers_sha256"`
	ModelSHA256  string `json:"model_sha256"`
}

// rerun compares the equation that explains the outcome of a run with the
// specifications that its model declares.
func (r *Run) rerun(all []Equation, order Order) (Rerun, error) {
	out := Rerun{Run: r.Ref, State: NotExecutable, Reasons: []string{}, Options: []Option{}}
	e := r.Estimate
	if e == nil {
		out.Reasons = append(out.Reasons, "no_model_declaration")
		return out, nil
	}
	out.LeversSHA256, out.ModelSHA256 = e.LeversSHA256, e.SHA256
	i := slices.IndexFunc(all, r.explains)
	if i < 0 {
		if !order.Executable() {
			out.Reasons = append(out.Reasons, "graph")
		} else {
			out.State = TargetRemoved
		}
		return out, nil
	}
	q := all[i]
	out.Equation = q.Outcome.Node
	if out.Reasons = q.blocked(); len(out.Reasons) > 0 {
		return out, nil
	}
	x, err := r.estimable(q, nil)
	if err != nil {
		return out, err
	}
	if out.Estimable = &x; x.State == No {
		out.Reasons = append(out.Reasons, x.Reasons...)
	}
	m, err := r.mapping(q)
	if no := (*library.Refused)(nil); errors.As(err, &no) {
		out.Reasons = append(out.Reasons, no.Reasons...)
	} else if err != nil {
		return out, err
	}
	if len(out.Reasons) > 0 {
		return out, nil
	}
	m.FixedEffects = list(e.Settings.FixedEffects)
	want, now := m.names(), canonicals(e.Settings.Terms)
	known := !slices.ContainsFunc(q.factors(), func(f Factor) bool { return r.same(r.named(f)) != Yes })
	switch {
	case r.reported(q) == nil:
		out.State = TargetRemoved
		out.Reasons = append(out.Reasons, "need_target:"+r.Target)
		return out, nil
	case known && slices.Equal(want, now):
		out.State = NoChange
		return out, nil
	}
	if known {
		if out.Options, err = r.options(m, want); err != nil {
			return out, err
		}
	}
	if out.State = Ready; len(out.Options) == 0 {
		out.State = SpecGap
		out.Gap = &Gap{without(want, now), without(now, want), "需要先在模型声明和脚本中加入这个规格"}
	}
	return out, nil
}

func without(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(x string) bool { return slices.Contains(b, x) })
}

func (r *Run) options(m Mapping, want []string) ([]Option, error) {
	e, out := r.Estimate, []Option{}
	for _, l := range e.levers {
		if l.Kind != "model" {
			continue
		}
		current, at := e.current(l)
		if at < 0 {
			continue
		}
		for value, raw := range l.Values {
			argv, err := arguments(raw)
			if err != nil {
				return nil, err
			}
			next := slices.Concat(e.argv[:at], argv, e.argv[at+len(current.argv):])
			s, err := e.settings(next)
			if err != nil {
				return nil, err
			}
			terms := s.Terms
			s.Terms = e.Settings.Terms
			if value == current.value || !slices.Equal(canonicals(terms), want) || fs.Digest(s) != fs.Digest(e.Settings) {
				continue
			}
			o := Option{Lever: LeverValue{l.ID, l.Flag, current.value, value}, Terms: want}
			o.Mapping = m
			o.Mapping.Lever = &o.Lever
			o.Argv.Before, o.Argv.After = e.argv, next
			if o.ID, err = refs.Digest(map[string]any{"run": r.Ref, "equation": m.Equation, "mapping": o.Mapping, "lever": o.Lever}); err != nil {
				return nil, err
			}
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b Option) int {
		return strings.Compare(a.Lever.Lever+" "+a.Lever.Value, b.Lever.Lever+" "+b.Lever.Value)
	})
	return out, nil
}

type chosen struct {
	value string
	argv  []string
}

// current finds the value of a lever in the command, and where its words begin.
// One value can begin like another, and then the longer one was given.
func (e *Estimate) current(l lever) (chosen, int) {
	at := slices.Index(e.argv, l.Flag) + 1
	if at == 0 {
		return chosen{}, -1
	}
	best := chosen{}
	for _, value := range slices.Sorted(maps.Keys(l.Values)) {
		argv, err := arguments(l.Values[value])
		if err == nil && len(argv) > len(best.argv) && at+len(argv) <= len(e.argv) && slices.Equal(e.argv[at:at+len(argv)], argv) {
			best = chosen{value, argv}
		}
	}
	if best.argv == nil {
		return best, -1
	}
	return best, at
}

func arguments(raw json.RawMessage) ([]string, error) {
	var x struct {
		Argv []string `json:"argv"`
	}
	if json.Unmarshal(raw, &x) != nil {
		return nil, refs.ErrDamaged
	}
	return x.Argv, nil
}

// settings applies the options of a command to the declared base.
func (e *Estimate) settings(argv []string) (s estmodel.Settings, err error) {
	s = e.Declaration.Base
	for flag, values := range e.Declaration.Flags {
		if patch, ok := values[option(argv, flag)]; ok {
			if s, err = patched(s, patch); err != nil {
				return s, err
			}
		}
	}
	return s, nil
}

// bound is what a derived run was made for. It never changes.
type bound struct {
	Model      refs.Ref       `json:"model"`
	Equation   string         `json:"equation"`
	Mapping    Mapping        `json:"mapping"`
	Lever      LeverValue     `json:"lever"`
	Projection lineage.Theory `json:"projection"`
	BaseRun    refs.Ref       `json:"base_run"`
	Proposal   *refs.Receipt  `json:"proposal,omitempty"`
}

// proposal asks for the run of an option. The request of the proposal follows
// from the request of the change, so a repeated one is the same proposal.
func (s *Store) proposal(request, reason string, model refs.Object, x Rerun, o Option, theory lineage.Theory) (refs.Proposal, error) {
	child := "rerun-" + fs.Digest([]string{request, o.ID})[:32]
	input, err := encode(branch.Input{RequestID: child, Base: branch.Base{Run: x.Run.ID}, Scope: "model", Reason: reason,
		Changes: []branch.Change{{Lever: o.Lever.Lever, Old: o.Lever.Old, New: o.Lever.Value}},
		Label:   "按模型重算：" + o.Lever.Value, Purpose: "检验模型 " + model.Ref.ID + " 的方程 " + o.Mapping.Equation, CreatedBy: "researcher"})
	if err != nil {
		return refs.Proposal{}, err
	}
	content, err := encode(bound{Model: model.Ref, Equation: o.Mapping.Equation, Mapping: o.Mapping, Lever: o.Lever, Projection: theory, BaseRun: x.Run})
	return refs.Proposal{ChildRequestID: child, Input: input, Checks: refs.Checks{BaseRun: x.Run, LeversSHA256: x.LeversSHA256, ModelSHA256: x.ModelSHA256},
		Binding: refs.Binding{Model: model.Ref.ID, Content: content}}, err
}
