package branch

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type Reference struct {
	ID      string `json:"id"`
	Version int    `json:"version,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}
type Answer struct {
	Value string `json:"value"`
	Basis string `json:"basis"`
}
type JudgmentInput struct {
	Selection       string            `json:"selection"`
	Answers         map[string]Answer `json:"answers"`
	Fields          []string          `json:"fields,omitempty"`
	MissingEvidence []string          `json:"missing_evidence"`
	Supersedes      int               `json:"supersedes,omitempty"`
}
type Judgment struct {
	Schema          string `json:"schema"`
	ID              string `json:"id"`
	Version         int    `json:"version"`
	At              string `json:"at"`
	SelectionSHA256 string `json:"selection_sha256"`
	JudgmentInput
	MatchingFields    map[string]map[string]string `json:"matching_fields"`
	ConflictingFields map[string]map[string]string `json:"conflicting_fields"`
}
type excerpt struct {
	Run          string `json:"run"`
	Record       string `json:"record"`
	Start        int    `json:"start"`
	End          int    `json:"end"`
	Text         string `json:"text"`
	RecordSHA256 string `json:"record_sha256"`
	Unit         string `json:"unit"`
}
type selection struct {
	Schema    string                              `json:"schema"`
	ID        string                              `json:"id"`
	RequestID string                              `json:"request_id"`
	Synthetic bool                                `json:"synthetic"`
	Context   struct{ Run, Study, Branch string } `json:"context"`
	Items     []excerpt                           `json:"items"`
}

func (d *Dispatcher) selection(id string, b *baseData) (*selection, string, error) {
	if !valid(id) {
		return nil, "", ErrInvalid
	}
	raw, e := readFile(d.work, "selections/"+id+"/selection.json")
	if e != nil {
		return nil, "", e
	}
	var s selection
	if json.Unmarshal(raw, &s) != nil || s.Schema != "ariadne.selection/v1" || s.ID != id || id != "sel-"+hash([]byte(s.Context.Run + "\n" + s.RequestID))[:32] || len(s.Items) < 1 || len(s.Items) > 20 {
		return nil, "", ErrInvalid
	}
	if b != nil {
		if s.Context.Run != b.Run || s.Context.Branch != b.Branch || s.Context.Study != b.decl.Study.ID || s.Synthetic != b.decl.Synthetic {
			return nil, "", ErrScope
		}
		for _, v := range s.Items {
			x := b.data["record"][v.Record]
			text := x[b.col("record", "text")]
			rs := []rune(text)
			if x == nil || v.Run != b.Run || v.Unit != x[b.col("record", "unit")] || v.RecordSHA256 != hash([]byte(text)) || v.Start < 0 || v.End <= v.Start || v.End > len(rs) || v.Text != string(rs[v.Start:v.End]) {
				return nil, "", ErrStale
			}
		}
	}
	return &s, hash(raw), nil
}
func judgmentPath(id string, n int) string { return fmt.Sprintf("judgments/%s/v%d.json", id, n) }
func (d *Dispatcher) Judgments(selectionID string) ([]Judgment, error) {
	if !valid(selectionID) {
		return nil, ErrInvalid
	}
	id := "judg-" + hash([]byte(selectionID))[:32]
	var out []Judgment
	files, e := list(d.work, "judgments/"+id)
	if e != nil {
		return nil, e
	}
	for i := range files {
		v, e := readJSON[Judgment](d.work, judgmentPath(id, i+1))
		if e != nil || v.ID != id || v.Version != i+1 || v.Supersedes != i || v.Selection != selectionID {
			return nil, ErrStale
		}
		out = append(out, *v)
	}
	return out, nil
}
func (d *Dispatcher) Judge(in JudgmentInput) (*Judgment, error) {
	return locked(d, func() (*Judgment, error) {
		j, e := d.judge(in, in.Supersedes+1, "")
		if e != nil {
			return nil, e
		}
		if e = write(d.work, judgmentPath(j.ID, j.Version), encode(j)); e != nil {
			return nil, e
		}
		return j, syncDir(d.work, "judgments/"+j.ID)
	})
}
func (d *Dispatcher) judge(in JudgmentInput, version int, at string) (*Judgment, error) {
	s, _, e := d.selection(in.Selection, nil)
	if e != nil {
		return nil, e
	}
	b, e := d.base(s.Context.Run)
	if e != nil {
		return nil, e
	}
	s, digest, e := d.selection(in.Selection, b)
	if e != nil {
		return nil, e
	}
	keys := map[string]bool{}
	for _, v := range s.Items {
		keys[v.Record] = true
	}
	if len(keys) < 2 || len(in.Answers) != 6 {
		return nil, ErrInvalid
	}
	for _, k := range []string{"duplicate_capture", "same_account", "same_event", "same_phenomenon", "original_speaker", "text_source"} {
		a := in.Answers[k]
		if !slices.Contains([]string{"yes", "no", "undetermined"}, a.Value) || strings.TrimSpace(a.Basis) == "" {
			return nil, fmt.Errorf("%w: %s", ErrInvalid, k)
		}
	}
	old, e := d.Judgments(s.ID)
	if e != nil {
		return nil, e
	}
	if in.Supersedes != len(old) || version != len(old)+1 {
		return nil, ErrConflict
	}
	if at == "" {
		at = now()
	}
	j := &Judgment{Schema: "ariadne.judgment/v1", ID: "judg-" + hash([]byte(s.ID))[:32], At: at, Version: version, SelectionSHA256: digest, JudgmentInput: in, MatchingFields: map[string]map[string]string{}, ConflictingFields: map[string]map[string]string{}}
	ref := b.data["record"][s.Items[0].Record]
	fields := in.Fields
	if len(fields) == 0 {
		fields = slices.Sorted(maps.Keys(ref))
	}
	for _, k := range fields {
		if _, ok := ref[k]; !ok {
			return nil, ErrInvalid
		}
		vals := map[string]string{}
		match := true
		for key := range keys {
			val := b.data["record"][key][k]
			vals[key] = val
			match = match && val == ref[k]
		}
		if match {
			j.MatchingFields[k] = vals
		} else {
			j.ConflictingFields[k] = vals
		}
	}
	return j, nil
}
