// Package egress composes deliveries from verified references only. Numbers
// typed by a researcher in RecordInput are statements, not archive statistics;
// they pass through unchanged after the per-record disclosure checks.
package egress

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const schema = "ariadne.egress/v1"

var ErrRestricted = errors.New("受限内容，禁止外发")
var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}$`)
var selectionID = regexp.MustCompile(`^sel-[a-f0-9]{32}$`)
var deliveryID = regexp.MustCompile(`^[a-z0-9-]{1,200}$`)
var fingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validID(id string) bool { return deliveryID.MatchString(id) && id != "ledger" && id != "requests" }
func hash(b []byte) string   { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type Access struct {
	Recipient     string `json:"recipient"`
	Study         string `json:"study"`
	Channel       string `json:"channel"`
	Level         string `json:"level"`
	PolicyVersion int    `json:"policy_version"`
	Selection     string `json:"selection,omitempty"`
	GrantID       string `json:"grant_id,omitempty"`
	// Records from before this was written say nothing here.
	Synthetic jobs.StudyKind `json:"synthetic,omitzero"`
}

type Reference struct {
	Kind   string `json:"kind"`
	ID     string `json:"id,omitempty"`
	TaskID string `json:"task_id,omitempty"`
	Seed   string `json:"seed,omitempty"`
}
type Report struct {
	Run     string   `json:"run"`
	Units   []string `json:"units,omitempty"`
	Rules   []string `json:"rules,omitempty"`
	Compare string   `json:"compare,omitempty"`
}

type Record struct {
	Schema string `json:"schema"`
	ID     string `json:"id"`
	Access
	SelectionSHA256 string `json:"selection_sha256,omitempty"`
	Kind            string `json:"kind"`
	SHA256          string `json:"sha256"`
	Bytes           int    `json:"bytes"`
	Passed          bool   `json:"passed"`
	Reason          string `json:"reason,omitempty"`
	LedgerSHA256    string `json:"ledger_sha256,omitempty"`
}

// Fields describes the archive schema, not the contents of a delivery.
type Fields struct {
	Key, Account, Text, Label string
	Relations                 []string
}
type Catalog struct {
	runs, base string
	run        *lineage.Run
	data       map[string][][]string
	scripts    map[string]string
	fields     Fields
	fault      func(string)
	// Proposal reads a proposal that its own package has proven to be whole.
	// Without it no review can show one.
	Proposal func(id string) (Proposal, error)
}

// Proposal is what a reviewer sees of a proposal, and the digest of all of it.
type Proposal struct {
	SHA256  string `json:"-"`
	Scope   string `json:"scope"`
	Changes any    `json:"changes"`
	Purpose string `json:"purpose"`
	Reason  string `json:"reason"`
}

func Open(runs, run string, fields Fields) (*Catalog, error) {
	if !identifier.MatchString(run) || fields.Label == "" || fields.Key == "" || fields.Text == "" || fields.Account == "" {
		return nil, ErrRestricted
	}
	dir := filepath.Join(runs, run)
	r := lineage.Open(dir)
	if !r.Eligibility.OK() {
		return nil, ErrRestricted
	}
	level := r.Declaration.Levels["record"]
	if slices.Contains(fields.Relations, fields.Text) || slices.Contains(fields.Relations, fields.Label) ||
		fields.Label == fields.Key || fields.Label == fields.Account || fields.Label == fields.Text ||
		fields.Key != level.Key || fields.Text != level.Columns["text"] || fields.Account != level.Columns["account"] {
		return nil, ErrRestricted
	}
	v, e := baseline.OpenVerified(dir)
	if e != nil {
		return nil, e
	}
	defer v.Close()
	fields.Relations = slices.Clone(fields.Relations)
	c := &Catalog{runs: runs, run: r, base: v.RunSHA256(), fields: fields, data: map[string][][]string{}, scripts: map[string]string{}}
	for _, f := range v.Manifest.Files {
		name := "evidence/files/" + f.Path
		switch f.Role {
		case "script":
			raw, e := v.Evidence(name)
			if e != nil {
				return nil, e
			}
			c.scripts[f.Path] = string(raw)
		case "input", "data":
			csv, e := v.CSV(name)
			if e != nil || csv == nil {
				return nil, ErrRestricted
			}
			rows, e := csv.ReadAll()
			if e != nil || len(rows) == 0 {
				return nil, ErrRestricted
			}
			if slices.Contains(rows[0], fields.Text) {
				for _, field := range []string{fields.Key, fields.Account, fields.Label} {
					if !slices.Contains(rows[0], field) {
						return nil, ErrRestricted
					}
				}
			}
			c.data[f.Path] = rows
		}
	}
	if c.data[strings.TrimPrefix(level.File, "evidence/files/")] == nil {
		return nil, ErrRestricted
	}
	return c, nil
}

type fragment struct {
	Run    string `json:"run"`
	Record string `json:"record"`
	Unit   string `json:"unit"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
	Text   string `json:"text"`
	Digest string `json:"record_sha256"`
}
type selection struct {
	digest  string
	text    map[string]string
	allowed map[string]bool
	omitted []string
	labels  map[string]string
}

func (c *Catalog) selection(s *jobs.Store, id string) (selection, error) {
	var sel selection
	var file struct {
		Schema    string          `json:"schema"`
		ID        string          `json:"id"`
		RequestID string          `json:"request_id"`
		Context   lineage.Context `json:"context"`
		Synthetic *bool           `json:"synthetic"` // unsaid is not the same as real
		Items     []fragment      `json:"items"`
	}
	raw, e := s.Root.ReadFile("selections/" + id + "/selection.json")
	d := c.run.Declaration
	if e != nil || !uniqueJSON(raw) || json.Unmarshal(raw, &file) != nil || file.Schema != "ariadne.selection/v1" || file.ID != id || id != "sel-"+hash([]byte(c.run.ID + "\n" + file.RequestID))[:32] || file.Context.Run != c.run.ID || file.Context.Study != d.Study.ID || file.Context.Branch != d.Branch.ID || file.Synthetic == nil || *file.Synthetic != d.Synthetic || len(file.Items) < 1 || len(file.Items) > 20 {
		return sel, ErrRestricted
	}
	sel = selection{digest: hash(raw), text: map[string]string{}, allowed: map[string]bool{}, labels: map[string]string{}}
	slices.SortFunc(file.Items, func(a, b fragment) int { return a.Start - b.Start })
	ends := map[string]int{}
	for _, f := range file.Items {
		r, e := c.run.Record(f.Record)
		if e != nil || f.Run != c.run.ID || r.Unit == nil || f.Unit != *r.Unit || r.Text == nil || f.Digest != hash([]byte(*r.Text)) {
			return selection{}, ErrRestricted
		}
		rs := []rune(*r.Text)
		if f.Start < 0 || f.End <= f.Start || f.End > len(rs) || f.Text != string(rs[f.Start:f.End]) {
			return selection{}, ErrRestricted
		}
		prev := ends[f.Record]
		if f.End <= prev {
			continue
		}
		if f.Start > prev {
			sel.omitted = append(sel.omitted, normalize(string(rs[prev:f.Start])))
		}
		if prev > 0 && f.Start >= prev {
			sel.text[f.Record] += "……"
		}
		sel.text[f.Record] += string(rs[max(f.Start, prev):f.End])
		ends[f.Record] = f.End
		sel.allowed[f.Record] = true
	}
	rows := c.data[strings.TrimPrefix(d.Levels["record"].File, "evidence/files/")]
	key, label := slices.Index(rows[0], c.fields.Key), slices.Index(rows[0], c.fields.Label)
	for _, row := range rows[1:] {
		if end := ends[row[key]]; end > 0 {
			sel.labels[row[key]] = row[label]
			r, _ := c.run.Record(row[key])
			sel.omitted = append(sel.omitted, normalize(string([]rune(*r.Text)[end:])))
		}
	}
	if len(sel.labels) != len(sel.allowed) {
		return selection{}, ErrRestricted
	}
	return sel, nil
}
func (a Access) valid() bool {
	return fingerprint.MatchString(a.Recipient) && identifier.MatchString(a.Study) && identifier.MatchString(a.Channel) &&
		((a.Level == "excerpt" && selectionID.MatchString(a.Selection) && identifier.MatchString(a.GrantID)) || ((a.Level == "full" || a.Level == "summary") && a.Selection == "" && a.GrantID == ""))
}

// deny makes a refusal of an error. What somebody has to verify first is none: it may
// pass once that is done, so nobody must take it for the last word.
func deny(e error) error {
	if errors.Is(e, jobs.ErrUnverified) {
		return e
	}
	return errors.Join(ErrRestricted, e)
}

// same says whether the record of a delivery belongs to the study of this one. It
// fails for one that has the id and does not say if it is synthetic.
func (r Record) same(a Access) (bool, error) {
	if r.Study != a.Study {
		return false, nil
	}
	if _, e := jobs.Owner("外發紀錄 "+receipt(r.ID), r.Study, r.Synthetic); e != nil {
		return false, e
	}
	return r.Synthetic == a.Synthetic, nil
}

// owns checks a task in the same way.
func (a Access) owns(t jobs.Task) error {
	same, e := t.SameStudy(jobs.Task{Study: a.Study, Synthetic: a.Synthetic})
	if e != nil || !same {
		return deny(e)
	}
	return nil
}
func (a Access) owner() refs.Study {
	return refs.Study{ID: a.Study, Synthetic: a.Synthetic == jobs.Synthetic}
}
func (c *Catalog) kind() jobs.StudyKind { return jobs.KindOf(c.run.Declaration.Synthetic) }
func (c *Catalog) own(a Access) error {
	study, e := jobs.Owner("外發條件", a.Study, a.Synthetic)
	if d := c.run.Declaration; e == nil && study != (refs.Study{ID: d.Study.ID, Synthetic: d.Synthetic}) {
		return ErrRestricted
	}
	return e
}

func (c *Catalog) authorize(s *jobs.Store, a Access, records map[string]Record) (selection, error) {
	var none selection
	if e := c.own(a); e != nil {
		return none, e
	}
	p, e := policy.Current(s, a.owner())
	if e != nil || a.PolicyVersion < max(1, p.Since) || a.PolicyVersion > p.Version {
		return none, deny(e)
	}
	ch := p.Channels[a.Channel]
	if ch.Fingerprint != a.Recipient || ch.Egress == "none" || a.Level == "full" && ch.Egress != "full" {
		return none, ErrRestricted
	}
	if a.Level != "excerpt" {
		return none, nil
	}
	sel, e := c.selection(s, a.Selection)
	if e != nil {
		return none, e
	}
	j := jobs.Job{Binding: jobs.Binding{Kind: "tool_call", Tool: "describe_unit", Executor: a.Recipient, PolicyVersion: a.PolicyVersion, GrantIDs: []string{a.GrantID}}}
	req, e := p.Authorize(&j, policy.Object{Study: a.Study, Synthetic: a.Synthetic, BaseRunSHA256: c.base, Selection: a.Selection, SelectionSHA256: sel.digest}, "read_excerpt")
	if e != nil {
		return none, ErrRestricted
	}
	used, unsure := 0, []string{}
	for _, id := range slices.Sorted(maps.Keys(records)) {
		r := records[id]
		if !r.Passed || r.GrantID != req.Grant {
			continue
		}
		if same, e := r.same(a); e != nil {
			unsure = append(unsure, receipt(id))
		} else if same {
			used++
		}
	}
	switch limit := req.Limits.Count; {
	case limit < 1 || used+len(unsure) < limit:
		return sel, nil
	case used < limit:
		return none, unclear(a.Study, unsure)
	}
	return none, ErrRestricted
}

func (sel selection) excerpts() []map[string]string {
	var out []map[string]string
	if len(sel.text) == 0 {
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(sel.text)) {
		out = append(out, map[string]string{"text": sel.text[id], "label": sel.labels[id]})
	}
	return out
}
