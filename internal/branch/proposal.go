package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type Change = baseline.LeverChange
type Input struct {
	RequestID string     `json:"request_id"`
	Base      Base       `json:"base"`
	Scope     string     `json:"scope"`
	Changes   []Change   `json:"changes"`
	Reason    string     `json:"reason"`
	Selection *Reference `json:"selection,omitempty"`
	Judgment  *Reference `json:"judgment,omitempty"`
	Label     string     `json:"label"`
	Purpose   string     `json:"purpose"`
	CreatedBy string     `json:"created_by"`
	Parents   []string   `json:"parents,omitempty"`
	Code      *Code      `json:"code,omitempty"`
	Replace   []Replace  `json:"replace,omitempty"`
}
type Proposal struct {
	Schema string `json:"schema"`
	ID     string `json:"id"`
	Input
	Generated     bool   `json:"generated,omitempty"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	// Prior is only part of the answer to a new proposal, never of the record.
	Prior []PriorDecision `json:"prior_decisions,omitempty"`
	// Set by validate. Nothing can derive changed code without it.
	change *scriptChange
	inputs map[string][]byte
}

func proposalID(base, request string) string {
	return "prop-" + hash([]byte(base + "\n" + request))[:32]
}
func (p Proposal) digest() string {
	p.ContentSHA256, p.CreatedAt, p.Prior = "", "", nil
	return canonical(p)
}
func (p *Proposal) dir() string    { return "proposals/" + p.ID }
func (p *Proposal) source() string { return p.dir() + "/source/" + p.ContentSHA256 }
func (d *Dispatcher) Proposal(id string) (*Proposal, error) {
	if !valid(id) {
		return nil, ErrInvalid
	}
	p, e := readJSON[Proposal](d.work, "proposals/"+id+"/proposal.json")
	if e != nil {
		return nil, e
	}
	if !p.intact(id) {
		return nil, ErrStale
	}
	return p, nil
}
func (p *Proposal) intact(id string) bool {
	return p.ID == id && p.Schema == "ariadne.proposal/v1" && p.ID == proposalID(p.Base.Run, p.RequestID) && p.ContentSHA256 == p.digest() && p.Prior == nil
}

// ParseProposal reads the record of a proposal for a reader that has to know which
// content is data. Everything that says whether inputs are replaced has to agree,
// or the content could be taken for something else.
func ParseProposal(raw []byte, id string, study refs.Study) (*Proposal, error) {
	var p Proposal
	if json.Unmarshal(raw, &p) != nil || !bytes.Equal(encode(p), raw) {
		return nil, ErrInvalid
	}
	if !p.intact(id) {
		return nil, ErrStale
	}
	inputs := p.Scope == scopeInputs
	changed := slices.ContainsFunc(p.Changes, func(c Change) bool { return c.Lever == scopeInputs })
	if inputs != (len(p.Replace) > 0) || inputs != changed || inputs && (p.Code != nil) != (len(p.scripts()) > 0) {
		return nil, ErrScope
	}
	for i, r := range p.Replace {
		if i > 0 && p.Replace[i-1].Path >= r.Path || !contentHash.MatchString(r.SHA256) || !r.Source.from(r, study) {
			return nil, ErrScope
		}
	}
	return &p, nil
}

// CheckCode verifies the record and the content of the changed scripts that a
// proposal is bound to. read opens a file of the workspace. The result names the
// file that is missing or altered.
func (p *Proposal) CheckCode(read func(string) ([]byte, error)) (string, error) {
	if p.Code == nil {
		return "", nil
	}
	c, at, e := openChange(p.Code, read)
	if e == nil && p.Scope == scopeInputs && !slices.Equal(c.Files, p.scripts()) {
		e = ErrScope
	}
	return at, e
}
func (d *Dispatcher) Proposals() ([]Proposal, error) {
	dirs, e := list(d.work, "proposals")
	if e != nil {
		return nil, e
	}
	out := []Proposal{}
	for _, id := range dirs {
		p, e := d.Proposal(id)
		if e != nil {
			return nil, e
		}
		out = append(out, *p)
	}
	return out, nil
}
func (d *Dispatcher) Propose(in Input) (*Proposal, error) {
	return locked(d, func() (*Proposal, error) {
		b, e := d.pastBase(in.Base.Run)
		if e == nil {
			// A proposal that is on record is returned as it is.
			if _, old := d.Proposal(proposalID(b.Run, in.RequestID)); errors.Is(old, os.ErrNotExist) {
				e = d.fit(b)
			}
		}
		var p *Proposal
		if e == nil {
			p, e = d.propose(in, b, false)
		}
		if e != nil {
			return p, d.refuse(Request{Proposal: proposalID(in.Base.Run, in.RequestID), RequestID: in.RequestID, RequestedBy: in.CreatedBy}, in.Scope, e)
		}
		p.Prior, e = d.prior(p)
		return p, e
	})
}
func (d *Dispatcher) propose(in Input, b *baseData, generated bool) (*Proposal, error) {
	if !valid(in.RequestID) || strings.TrimSpace(in.Reason) == "" || strings.TrimSpace(in.Label) == "" || strings.TrimSpace(in.Purpose) == "" || strings.TrimSpace(in.CreatedBy) == "" {
		return nil, ErrInvalid
	}
	if in.Base != (Base{Run: b.Run}) && in.Base != b.Base {
		return nil, ErrStale
	}
	in = in.on(b.Base)
	p := &Proposal{Schema: "ariadne.proposal/v1", ID: proposalID(b.Run, in.RequestID), Input: in, Generated: generated}
	if in.Scope == "cell" && len(in.Changes) == 0 {
		for _, id := range in.Parents {
			q, e := d.Proposal(id)
			if e != nil {
				return nil, e
			}
			p.Changes = append(p.Changes, q.Changes...)
		}
	}
	if e := d.replacing(p, b); e != nil {
		return nil, e
	}
	if e := d.validate(p, b, true); e != nil {
		return nil, e
	}
	p.ContentSHA256 = p.digest()
	p.CreatedAt = now()
	old, e := d.Proposal(p.ID)
	if e == nil {
		if old.ContentSHA256 != p.ContentSHA256 {
			return nil, ErrConflict
		}
		return old, nil
	}
	if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if e = d.record(p); e != nil {
		return nil, e
	}
	return p, nil
}

// on names the whole base and brings the lists into their order. An omitted list
// of changed code and an empty one, or another key order, are one proposal.
func (in Input) on(base Base) Input {
	in.Base = base
	if in.Code != nil {
		code := *in.Code
		code.Impact.Keys = append([]string{}, code.Impact.Keys...)
		slices.Sort(code.Impact.Keys)
		in.Code = &code
		in.Changes = append([]Change{}, in.Changes...)
	}
	in.Changes = slices.Clone(in.Changes)
	for i := range in.Changes {
		c := &in.Changes[i]
		c.Base, c.Add, c.Remove = slices.Clone(c.Base), slices.Clone(c.Add), slices.Clone(c.Remove)
		slices.Sort(c.Base)
		slices.Sort(c.Add)
		slices.Sort(c.Remove)
	}
	if in.Scope == scopeModel {
		slices.SortStableFunc(in.Changes, func(a, b Change) int { return strings.Compare(a.Lever, b.Lever) })
	}
	return in
}

// asked says whether a proposal is what this input asks for.
func (p *Proposal) asked(in Input) bool {
	if in.Base != p.Base && in.Base != (Base{Run: p.Base.Run}) {
		return false
	}
	if in = in.on(p.Base); in.Scope == "cell" && len(in.Changes) == 0 {
		in.Changes = p.Changes // they follow from the parents, which are compared
	}
	if in.Scope == scopeInputs {
		// They follow from the files, which are compared.
		in.Replace = inOrder(in.Replace)
		if len(in.Changes) == 0 {
			in.Changes = p.Changes
		}
		if in.Code == nil {
			in.Code = p.Code
		}
	}
	in.Selection, in.Judgment = in.Selection.filled(p.Selection), in.Judgment.filled(p.Judgment)
	return canonical(in) == canonical(p.Input)
}

// filled is the reference as the proposal keeps it, if that is the one it names.
func (r *Reference) filled(kept *Reference) *Reference {
	if r != nil && kept != nil && r.SHA256 == "" && r.ID == kept.ID && r.Version == kept.Version {
		return kept
	}
	return r
}

// checked verifies what a proposal says about its base. It does not tell
// whether new work may start from it.
func (d *Dispatcher) checked(id string) (*Proposal, *baseData, error) {
	p, e := d.Proposal(id)
	if e != nil {
		return nil, nil, e
	}
	b, e := d.pastBase(p.Base.Run)
	if e != nil {
		return p, nil, e
	}
	return p, b, d.validate(p, b, false)
}

// ready is checked for new work.
func (d *Dispatcher) ready(id string) (*Proposal, *baseData, error) {
	p, b, e := d.checked(id)
	if e == nil {
		e = d.fit(b)
	}
	if e == nil {
		_, e = d.fetch(p, b)
	}
	return p, b, e
}
func (d *Dispatcher) validate(p *Proposal, b *baseData, creating bool) error {
	if p.Base != b.Base {
		return ErrStale
	}
	if p.Generated != (p.Scope == "sweep") || (len(p.Replace) > 0) != (p.Scope == scopeInputs) || (p.Code != nil) != (p.Scope == "code") && p.Scope != scopeInputs {
		return ErrScope
	}
	if p.Scope == "cell" {
		if len(p.Parents) != 2 || len(p.Changes) != 2 || p.Changes[0].Lever == p.Changes[1].Lever || p.Selection != nil || p.Judgment != nil {
			return ErrScope
		}
		for i, id := range p.Parents {
			q, e := d.Proposal(id)
			if e != nil {
				return e
			}
			if q.Generated || slices.Contains([]string{"cell", scopeInputs, scopeModel}, q.Scope) || len(q.Changes) != 1 || !reflect.DeepEqual(q.Changes[0], p.Changes[i]) {
				return ErrScope
			}
			if e = d.validate(q, b, false); e != nil {
				return e
			}
		}
		return nil
	}
	if len(p.Parents) > 0 {
		return ErrScope
	}
	if p.Scope == scopeInputs {
		return d.validateReplace(p, b, creating)
	}
	if p.Scope == scopeModel {
		if e := b.admitsModel(p.Changes); e != nil {
			return e
		}
		if creating {
			if e := b.admitsCommand(p); e != nil {
				return e
			}
		}
		_, _, e := d.references(p, b, creating, false)
		return e
	}
	if p.Code != nil {
		if p.Changes == nil || len(p.Changes) != 0 {
			return ErrScope
		}
		unit, keys, e := d.references(p, b, creating, slices.Contains([]string{"record", "group", "class", "product"}, p.Code.Impact.Scope))
		if e != nil {
			return e
		}
		return d.validateCode(p, b, unit, keys)
	}
	if len(p.Changes) != 1 {
		return ErrScope
	}
	lever := map[string]string{"group": "restore", "class": "restore", "record": "restore_record", "product": "exclude_product", "definition": "definition", "batch": "dedupe", "sweep": "restore"}[p.Scope]
	c := &p.Changes[0]
	l, ok := b.levers[lever]
	if !ok || c.Lever != lever {
		return ErrScope
	}
	unit, keys, e := d.references(p, b, creating, l.Kind == "set")
	if e != nil {
		return e
	}
	if l.Kind != "set" {
		if _, ok := l.Values[c.New]; !ok || c.Old != b.values[lever] || c.New == c.Old || len(c.Base)+len(c.Add)+len(c.Remove) != 0 {
			return ErrScope
		}
		return nil
	}
	slices.Sort(c.Base)
	slices.Sort(c.Add)
	slices.Sort(c.Remove)
	if c.Old != "" || c.New != "" || !slices.Equal(c.Base, b.sets[lever]) {
		return fmt.Errorf("%w: 基准集合不符", ErrScope)
	}
	delta := append(slices.Clone(c.Add), c.Remove...)
	if len(delta) == 0 || !unique(delta) {
		return ErrScope
	}
	for _, k := range c.Add {
		if slices.Contains(c.Base, k) {
			return ErrScope
		}
	}
	for _, k := range c.Remove {
		if !slices.Contains(c.Base, k) {
			return ErrScope
		}
	}
	switch p.Scope {
	case "record":
		for _, k := range delta {
			if !keys[k] {
				return ErrScope
			}
		}
	case "group":
		if len(delta) != 1 || delta[0] != unit {
			return ErrScope
		}
	case "product":
		if len(delta) != 1 || delta[0] != b.product(unit) {
			return ErrScope
		}
	case "class":
		var want []string
		for _, k := range b.class(unit) {
			if !slices.Contains(c.Base, k) {
				want = append(want, k)
			}
		}
		if !slices.Equal(delta, want) {
			return ErrScope
		}
	case "sweep":
		if len(c.Add) != 1 || len(delta) != 1 || b.data["sample"][delta[0]] == nil {
			return ErrScope
		}
	default:
		return ErrScope
	}
	return nil
}

// references checks the selection and the judgment that a proposal cites.
// A local effect needs a selection within one unit.
func (d *Dispatcher) references(p *Proposal, b *baseData, creating, local bool) (string, map[string]bool, error) {
	var unit string
	keys := map[string]bool{}
	if p.Selection != nil {
		if p.Generated || p.Selection.Version != 0 {
			return "", nil, ErrScope
		}
		s, h, e := d.selection(p.Selection.ID, b)
		if e != nil {
			return "", nil, e
		}
		if creating && p.Selection.SHA256 == "" {
			p.Selection = &Reference{ID: s.ID, SHA256: h}
		}
		if p.Selection.SHA256 != h {
			return "", nil, ErrStale
		}
		unit = s.Items[0].Unit
		for _, x := range s.Items {
			if local && (x.Unit != unit || unit == "" || x.Unit != b.member(x.Record, "unit")) {
				return "", nil, ErrScope
			}
			keys[x.Record] = true
		}
	} else if !p.Generated && local {
		return "", nil, ErrScope
	}
	if ref := p.Judgment; ref != nil {
		if p.Selection == nil || !valid(ref.ID) || ref.Version < 1 {
			return "", nil, ErrScope
		}
		j, e := readJSON[Judgment](d.work, judgmentPath(ref.ID, ref.Version))
		if e != nil {
			return "", nil, e
		}
		if j.ID != ref.ID || j.Version != ref.Version || j.Selection != p.Selection.ID || j.SelectionSHA256 != p.Selection.SHA256 {
			return "", nil, ErrScope
		}
		h := hash(encode(j))
		if creating && ref.SHA256 == "" {
			p.Judgment = &Reference{ID: ref.ID, Version: ref.Version, SHA256: h}
		} else if ref.SHA256 != h {
			return "", nil, ErrStale
		}
	}
	return unit, keys, nil
}

// class lists the units of the same product that are in the sample.
func (b *baseData) class(unit string) []string {
	return slices.DeleteFunc(sorted(b.data["sample"]), func(k string) bool { return b.product(k) != b.product(unit) })
}
func (c ChangeSet) result() []string {
	keys := slices.Clone(c.Add)
	for _, key := range c.Base {
		if !slices.Contains(c.Remove, key) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

type ChangeSet Change

func (p *Proposal) allows(b *baseData, key, unit string) bool {
	if p.Scope == scopeInputs {
		return true // any row can follow the data; fixed names what cannot
	}
	if p.Scope == scopeModel {
		return key == "" && p.resamples(b)
	}
	if p.Code != nil {
		return p.Code.Impact.allows(b, key, unit)
	}
	for _, c := range p.Changes {
		switch c.Lever {
		case "dedupe", "definition":
			return true
		case "restore_record":
			if key != "" {
				if slices.Contains(c.Add, key) || slices.Contains(c.Remove, key) {
					return true
				}
			} else {
				for _, k := range append(slices.Clone(c.Add), c.Remove...) {
					if b.member(k, "unit") == unit {
						return true
					}
				}
			}
		case "restore", "exclude_product":
			k := unit
			if c.Lever == "exclude_product" {
				k = b.product(unit)
			}
			if slices.Contains(c.Add, k) || slices.Contains(c.Remove, k) {
				return true
			}
		}
	}
	return false
}
