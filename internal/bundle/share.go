package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

type object = map[string]any
type restrictions struct {
	long, short map[string]bool
	suppress    bool
}

func newRestrictions() *restrictions {
	return &restrictions{long: map[string]bool{}, short: map[string]bool{}}
}

func (r *restrictions) add(s string) {
	if s == "" {
		return
	}
	if _, e := strconv.ParseFloat(s, 64); e == nil || utf8.RuneCountInString(s) <= 3 {
		r.short[s] = true
	} else {
		r.long[s] = true
	}
}

func (r *restrictions) leak(field, v string) bool {
	for token := range r.long {
		if strings.Contains(v, token) {
			return true
		}
	}
	switch field {
	case "script":
		for _, token := range strings.FieldsFunc(v, func(c rune) bool { return strings.ContainsRune(" \t=,:;()[]{}\"'#/", c) }) {
			if r.short[token] {
				return true
			}
		}
	case "question", "key", "keys", "file", "name", "product", "text", "reason", "error", "sample_keys":
		return r.short[v]
	}
	return false
}

func (r *restrictions) inspect(b []byte) error {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return fail(Invalid, "document")
	}
	var walk func(string, any) error
	walk = func(field string, v any) error {
		switch x := v.(type) {
		case string:
			if r.leak(field, x) {
				return fail(Restricted, "text")
			}
		case []any:
			for _, item := range x {
				if e := walk(field, item); e != nil {
					return e
				}
			}
		case object:
			for k, item := range x {
				if r.leak("", k) {
					return fail(Restricted, "field")
				}
				if r.suppress {
					switch k {
					case "groups", "count", "counts", "n", "keys", "length", "names", "products", "months", "exits", "entered", "exited", "a_list", "b_list", "total_count", "sample_keys_list":
						return fail(SmallCell, "counts")
					case "sample_keys":
						if _, ok := item.(bool); !ok {
							return fail(SmallCell, "keys")
						}
					}
				}
				if e := walk(k, item); e != nil {
					return e
				}
			}
		}
		return nil
	}
	return walk("", v)
}

func (r *restrictions) check(a *archive) error {
	if e := r.inspect(storage.JSON(a.m)); e != nil {
		return e
	}
	for _, b := range a.members {
		if e := r.inspect(b); e != nil {
			return e
		}
	}
	return nil
}

func (r *restrictions) collect(c *catalog, id string, s Settings) error {
	decl := c.decl[id]
	level := decl.Levels["record"]
	b := c.files["runs/"+id+"/"+level.File].data
	rows, e := baseline.NewCSVReader(b).ReadAll()
	if e != nil || len(rows) == 0 {
		return fail(Invalid, "records")
	}
	col := slices.Index(rows[0], level.Columns["text"])
	key := slices.Index(rows[0], level.Key)
	if col < 0 || key < 0 {
		return fail(Invalid, "columns")
	}
	for _, row := range rows[1:] {
		if len(row) <= max(col, key) {
			return fail(Invalid, "columns")
		}
		r.add(row[col])
		r.add(row[key])
	}
	if !s.FileNames {
		for _, ref := range c.runs[id].ReferenceFiles {
			r.add(ref.Path)
			r.add(path.Base(ref.Path))
		}
	}
	for _, f := range c.runs[id].Files {
		if !s.FileNames {
			r.add(f.Path)
			r.add(path.Base(f.Path))
		}
	}
	return nil
}

func small(data []byte, k int) bool {
	var x any
	json.Unmarshal(data, &x)
	var visit func(any) bool
	visit = func(v any) bool {
		switch w := v.(type) {
		case object:
			for key, elem := range w {
				if key == "count" {
					if n, ok := elem.(float64); ok && n < float64(k) {
						return true
					}
				}
				if visit(elem) {
					return true
				}
			}
		case []any:
			for _, elem := range w {
				if visit(elem) {
					return true
				}
			}
		}
		return false
	}
	return visit(x)
}

// Project verified tables by explicit field allowlists; never copy nested
// objects (they may contain requests, diagnostics, or membership lists).
func projectTable(b []byte, suppress bool) object {
	var x object
	json.Unmarshal(b, &x)
	project := func(x object, names ...string) object {
		out := object{}
		for _, k := range names {
			if v, ok := x[k]; ok {
				switch v.(type) {
				case float64, string:
					out[k] = v
				case []any:
					if k == "ci" || k == "estimates" {
						out[k] = v
					}
				}
			}
		}
		return out
	}
	out := project(x, "schema", "first_divergence", "status", "total", "estimates")
	for _, key := range []string{"cells", "steps", "rows", "results", "checks"} {
		list, ok := x[key].([]any)
		if !ok {
			continue
		}
		rows := []object{}
		for _, elem := range list {
			row, ok := elem.(object)
			if !ok {
				continue
			}
			y := project(row, "cell", "status", "kind", "from", "to", "estimate", "se", "ci", "delta", "width_change", "id")
			if nested, ok := row["inference"].(object); ok {
				maps.Copy(y, project(nested, "estimate", "se", "ci"))
			}
			if nested, ok := row["interval"].(object); ok {
				y["interval"] = project(nested, "status", "ci")
			}
			if !suppress {
				maps.Copy(y, project(row, "n"))
			}
			rows = append(rows, y)
		}
		out[key] = rows
	}
	if alt, ok := x["alternative"].(object); ok {
		out["alternative"] = projectTable(storage.JSON(alt), suppress)
	}
	if suppress {
		out["reason_code"] = SmallCell
	}
	return out
}

// The verified models and comparison bytes are immutable. Computing
// disclosure policy below requires no file access or execution.
type checked struct {
	model *estmodel.Model
	a     *audit.Result
}

func (c *catalog) verifiedModels(runs, work string) ([]checked, error) {
	for _, f := range c.files {
		if f.class == Comparison && f.via == "table" && VerifyTable(runs, work, f.data) != nil {
			return nil, fail(Invalid, "comparison")
		}
	}
	var models []checked
	for _, id := range slices.Sorted(maps.Keys(c.runs)) {
		if specdiff.VerifyDerived(runs, work, id) != nil {
			return nil, fail(Unverified, "run")
		}
		m, e := estmodel.Open(runs, id)
		if e != nil {
			return nil, fail(Invalid, "model")
		}
		a, e := audit.Run(runs, id)
		if e != nil {
			return nil, fail(Invalid, "audit")
		}
		models = append(models, checked{m, a})
	}
	return models, nil
}

// Read diagnostics from source records, including embedded messages and
// JSONL. Published projections never supply the list of restricted values.
func (r *restrictions) messages(data []byte) {
	var visit func(any)
	visit = func(v any) {
		switch x := v.(type) {
		case object:
			for field, item := range x {
				switch field {
				case "reason", "error", "message":
					if text, ok := item.(string); ok {
						r.add(text)
					}
				}
				visit(item)
			}
		case []any:
			for _, item := range x {
				visit(item)
			}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var v any
		if dec.Decode(&v) != nil {
			return
		}
		visit(v)
	}
}

func (s *snapshot) share(c *catalog, models []checked, q Request) error {
	r := newRestrictions()
	s.restrictions = r
	settings := q.Settings
	var tables [][]byte
	counts := map[Class]int{}
	pending := map[string]int{}
	var decisions []object
	for _, p := range slices.Sorted(maps.Keys(c.files)) {
		f := c.files[p]
		counts[f.class]++
		if !settings.FileNames && f.via != "generated" {
			r.add(path.Base(p))
		}
		switch f.class {
		case Proposal, PreviewFile:
			// Source and preview copies include declarations with column
			// maps. Only parse the proposal and preview records as messages.
			if f.schema != "" {
				r.messages(f.data)
			}
		case Note, Refusal, Job, Unknown, DecisionFile, Session, Discussion, Adoption, Judgment, Event:
			r.messages(f.data)
		}
		switch f.class {
		case Comparison:
			if f.via != "table" {
				continue
			}
			var h tableMeta
			json.Unmarshal(f.data, &h)
			if h.Schema == "ariadne.contrast/v1" || h.Schema == "ariadne.audit-result/v1" {
				continue
			}
			if small(f.data, settings.SmallCellK) {
				r.suppress = true
			}
			tables = append(tables, f.data)
		case DecisionFile:
			if f.schema == "" {
				continue
			}
			var v struct{ Kind, At, Reason string }
			if json.Unmarshal(f.data, &v) != nil || !slices.Contains([]string{"adopt", "reject", "defer", "withdraw", "accept", "merge", "branch"}, v.Kind) {
				return fail(Invalid, "decision")
			}
			if _, e := time.Parse(time.RFC3339Nano, v.At); e != nil {
				return fail(Invalid, "decision.at")
			}
			r.add(v.Reason)
			decisions = append(decisions, object{"kind": v.Kind, "at": v.At})
		case Pending:
			pending["authorization"]++
		}
	}
	// Compare the whole release, including when no sequence table was saved.
	for _, x := range models {
		m, a := x.model, x.a
		if e := r.collect(c, m.Run, settings); e != nil {
			return e
		}
		if m.Report.N < settings.SmallCellK || m.Report.Inference.Groups != nil && *m.Report.Inference.Groups < settings.SmallCellK {
			r.suppress = true
		}
		for _, key := range m.Keys {
			product, _ := a.Labels(key)
			if !settings.ProductNames {
				r.add(product)
			}
		}
	}
	for _, from := range models {
		for _, to := range models {
			keep := map[string]bool{}
			for _, k := range to.model.Keys {
				keep[k] = true
			}
			groups := map[string]int{}
			for _, k := range from.model.Keys {
				if !keep[k] {
					p, m := from.a.Labels(k)
					groups["p/"+p]++
					groups["m/"+m]++
				}
			}
			for _, n := range groups {
				if n < settings.SmallCellK {
					r.suppress = true
				}
			}
		}
	}
	omitted := []Omission{}
	for _, class := range slices.Sorted(maps.Keys(counts)) {
		n := counts[class]
		o := Omission{Class: class}
		if !r.suppress {
			o.Count = &n
		}
		omitted = append(omitted, o)
	}
	s.Documents = map[string]json.RawMessage{}
	add := func(p string, v any, cl Class) {
		b := storage.JSON(v)
		s.Documents[p] = b
		s.members[p] = b
		s.Items = append(s.Items, Item{p, cl, estmodel.SHA(b), Include, Selected})
	}
	boundary := func(name, branch, sample, model string) {
		b := Boundary{name, q.Study, branch, sample, model, omitted, ""}
		if r.suppress {
			b.Reason = SmallCell
		}
		s.Boundary = append(s.Boundary, b)
	}
	doc := object{"question": q.Question, "decisions": decisions}
	if !r.suppress {
		doc["pending"] = pending
	}
	add("workspace/study.json", doc, Projection)
	scripts := map[string]bool{}
	labels := map[string]string{}
	for i, x := range models {
		m, a := x.model, x.a
		v := m.Report
		st := v.Inference
		name := fmt.Sprintf("run-%d", i+1)
		o := object{"estimate": st.Estimate, "se": st.SE, "ci": st.CI, "level": st.Level}
		if r.suppress {
			o["reason_code"] = SmallCell
		} else {
			o["n"] = v.N
			o["groups"] = st.Groups
			o["formula"] = v.Formula
			o["inference"] = m.Expected.Inference
			o["engine"] = object{"name": v.Engine.Name, "version": v.Engine.Version}
			var checks []object
			for _, ch := range a.Checks {
				checks = append(checks, object{"kind": ch.Kind, "status": ch.Status, "count": len(ch.Items)})
			}
			o["audit"] = checks
			var keys []string
			for _, key := range m.Keys {
				if labels[key] == "" {
					labels[key] = fmt.Sprintf("unit-%d", len(labels)+1)
				}
				if settings.SampleKeys && settings.ProductNames {
					keys = append(keys, key)
				} else {
					keys = append(keys, labels[key])
				}
			}
			o["keys"] = keys
		}
		for _, k := range m.Keys {
			if !settings.SampleKeys || r.suppress || !settings.ProductNames {
				r.add(k)
			}
		}
		add("runs/"+name+".json", o, Projection)
		boundary(name, c.decl[m.Run].Branch.ID, m.Expected.Sample, m.Expected.Engine)
		if !settings.Scripts {
			continue
		}
		for _, f := range c.runs[m.Run].Files {
			if f.Role != "script" || scripts[f.SHA256] {
				continue
			}
			scripts[f.SHA256] = true
			label := fmt.Sprintf("file-%d", len(scripts))
			script := c.files["runs/"+m.Run+"/evidence/files/"+f.Path].data
			if !utf8.Valid(script) || c.inputs[f.SHA256] {
				return fail(Restricted, label)
			}
			if settings.FileNames {
				label = path.Base(f.Path)
			}
			add(fmt.Sprintf("workspace/scripts/%d.json", len(scripts)), object{"file": label, "script": string(script)}, Script)
		}
	}
	for i, b := range tables {
		name := fmt.Sprintf("comparison-%d", i+1)
		v := projectTable(b, r.suppress)
		add("workspace/"+name+".json", v, Projection)
		boundary(name, "compared", "compared", v["schema"].(string))
	}
	for _, it := range s.Items {
		if it.Class == Script {
			var script struct{ Script string }
			json.Unmarshal(s.members[it.Path], &script)
			for i, line := range strings.Split(script.Script, "\n") {
				if r.leak("script", line) {
					return &Error{Restricted, []string{it.Path}, i + 1}
				}
			}
		}
	}
	return r.check(&archive{m: Manifest{Index: s.Index}, members: s.members})
}

// OpenShare reads a share without opening or creating a workspace. Documents
// contains only published projections. Missing keys are restricted.
func OpenShare(file string) (*Plan, error) {
	b, e := os.ReadFile(file)
	if e != nil {
		return nil, fail(Invalid, "zip")
	}
	a, e := unpack(b)
	if e != nil {
		return nil, clean(e)
	}
	if a.m.Profile != Share || len(a.gaps) != 0 || a.m.Settings.SmallCellK < 5 {
		return nil, fail(Invalid, "share")
	}
	r := newRestrictions()
	for _, x := range a.m.Boundary {
		if x.Reason == SmallCell {
			r.suppress = true
		}
	}
	if e = r.check(a); e != nil {
		return nil, e
	}
	p := &Plan{Index: a.m.Index, PreviewSHA256: a.m.PreviewSHA256, Documents: map[string]json.RawMessage{}}
	for _, it := range a.m.Items {
		if it.Class != Projection && !(it.Class == Script && a.m.Settings.Scripts) {
			return nil, fail(Restricted, "class")
		}
		p.Documents[it.Path] = a.members[it.Path]
	}
	return p, nil
}
