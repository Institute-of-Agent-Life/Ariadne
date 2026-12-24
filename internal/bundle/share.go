package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

type object = map[string]any
type restrictions struct {
	long, short map[string]bool
	phrases     map[string]phrase
	names       map[string]bool // short titles and remarks, which only a whole field repeats
	suppress    bool
}

func newRestrictions() *restrictions {
	return &restrictions{long: map[string]bool{}, short: map[string]bool{}, phrases: map[string]phrase{}, names: map[string]bool{}}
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

// phrase is what a person wrote, in the forms in which it is looked for.
type phrase struct {
	plain  string         // without spaces and punctuation
	signed string         // with the punctuation that is not only around it, as in "C#"
	word   *regexp.Regexp // of a short Latin word
}

// say restricts what a person wrote. Numbers and dates among it are values like
// any other.
func (r *restrictions) say(s string) {
	r.add(s)
	whole := squeeze(s)
	p := phrase{plain: normalize(s), signed: whole}
	_, e := strconv.ParseFloat(s, 64)
	number := strings.ContainsFunc(s, unicode.IsDigit) && (e == nil || strings.TrimFunc(p.plain, unicode.IsDigit) == "")
	if number || whole == "" {
		return
	}
	if p.plain != "" {
		p.signed = strings.TrimFunc(p.signed, func(c rune) bool { return strings.ContainsRune(stops, c) })
	}
	if shortWord.MatchString(p.plain) {
		letters := strings.Split(p.plain, "")
		p.word = regexp.MustCompile(`(^|[^\p{Latin}\p{Nd}])` + strings.Join(letters, `[\s\p{Z}\p{P}\p{Cf}]*`) + `([^\p{Latin}\p{Nd}]|$)`)
	}
	r.phrases[whole] = p
}

// name restricts a title, a label or a remark. A short one is often an ordinary word
// that scripts and lists of columns hold as well.
func (r *restrictions) name(s string) {
	if utf8.RuneCountInString(normalize(s)) >= 6 {
		r.say(s)
	} else if s = bare(s); s != "" {
		r.names[s] = true
	}
}

// bare is a text without spaces and punctuation, or its signs if it has nothing else.
func bare(s string) string {
	if plain := normalize(s); plain != "" {
		return plain
	}
	return squeeze(s)
}

// stops are the signs that end, part or quote a sentence. Around a phrase they are
// not a part of it.
const stops = ".,;:!?'\"()[]{}。，、；：…—「」『』“”‘’《》〈〉【】"

var shortWord = regexp.MustCompile(`^\p{Latin}{2,3}$`)

// fold maps the wide form of a character and its capital to the common one.
func fold(c rune) rune {
	if c >= 0xff01 && c <= 0xff5e {
		c -= 0xfee0
	}
	return unicode.ToLower(c)
}

func squeeze(s string) string {
	return strings.Map(func(c rune) rune {
		if unicode.IsSpace(c) || unicode.Is(unicode.Cf, c) {
			return -1
		}
		return fold(c)
	}, s)
}

func normalize(s string) string {
	return strings.Map(func(c rune) rune {
		if unicode.IsPunct(c) {
			return -1
		}
		return c
	}, squeeze(s))
}

// said finds a phrase of two or more characters anywhere in a text. One of a
// single character has to be the whole text, or else a "是" among the reasons
// would stop every release. One of up to three Latin letters has to be a word, so
// that "ok" is not found in "token". With a sign in it, as in "A/B", it is also
// found as it was written.
func (r *restrictions) said(v string) bool {
	plain, signed, folded := normalize(v), squeeze(v), strings.Map(fold, v)
	for _, p := range r.phrases {
		found := plain == p.plain && plain != "" || signed == p.signed ||
			p.signed != p.plain && utf8.RuneCountInString(p.signed) > 1 && strings.Contains(signed, p.signed)
		switch {
		case p.word != nil:
			found = found || p.word.MatchString(folded)
		case utf8.RuneCountInString(p.plain) > 1:
			found = found || strings.Contains(plain, p.plain)
		}
		if found {
			return true
		}
	}
	return false
}

func (r *restrictions) leak(field, v string) bool {
	for token := range r.long {
		if strings.Contains(v, token) {
			return true
		}
	}
	if field != "" && r.said(v) {
		return true
	}
	if field != "" && field != "script" && r.names[bare(v)] { // a line is not a whole script
		return true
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

// inspect tells in which field a restricted value is, and never the value.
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
				return fail(Restricted, field)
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
					case "groups", "count", "counts", "n", "keys", "length", "names", "products", "months", "exits", "entered", "exited", "a_list", "b_list", "total_count", "sample_keys_list", "mismatches", "audit":
						return fail(SmallCell, "counts")
					case "total":
						if _, ok := item.(object); ok {
							return fail(SmallCell, "counts")
						}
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
	in := func(file string, b []byte) error {
		e := r.inspect(b)
		var bad *Error
		if errors.As(e, &bad) {
			bad.Paths = append([]string{file}, bad.Paths...)
		}
		return e
	}
	if e := in("bundle.json", storage.JSON(a.m)); e != nil {
		return e
	}
	for _, p := range slices.Sorted(maps.Keys(a.members)) {
		if e := in(p, a.members[p]); e != nil {
			return e
		}
	}
	return nil
}

// column returns the values of one column of an archived CSV file. A path is
// relative to the run, as in the lineage declaration.
func (c *catalog) column(id, file, name string) ([]string, error) {
	rows, e := baseline.NewCSVReader(c.files["runs/"+id+"/"+file].data).ReadAll()
	if e != nil || len(rows) == 0 {
		return nil, fail(Invalid, "records")
	}
	i := slices.Index(rows[0], name)
	if i < 0 {
		return nil, fail(Invalid, "columns")
	}
	var out []string
	for _, row := range rows[1:] {
		if len(row) <= i {
			return nil, fail(Invalid, "columns")
		}
		out = append(out, row[i])
	}
	return out, nil
}

// collect restricts values that the archived files hold, whether or not they
// reached the sample. Record keys and texts are never released. Unit keys and
// product names follow the settings, unless small cells are suppressed. Then a
// key that is absent would give the cell away. Call it once that is known.
func (r *restrictions) collect(c *catalog, x checked, s Settings) error {
	id, decl := x.model.Run, c.decl[x.model.Run]
	units, products := !s.SampleKeys || !s.ProductNames || r.suppress, !s.ProductNames || r.suppress
	add := func(restricted bool, file, name string) error {
		if !restricted || file == "" || name == "" {
			return nil
		}
		values, e := c.column(id, file, name)
		for _, v := range values {
			r.add(v)
		}
		return e
	}
	var audited struct {
		Candidates struct{ Table, Key, Entity string }
	}
	const files = "evidence/files/"
	if json.Unmarshal(c.files["runs/"+id+"/"+files+"audit.json"].data, &audited) != nil {
		return fail(Invalid, "audit.json")
	}
	candidates, listed := audited.Candidates, x.model.Declaration.Products
	e := errors.Join(
		add(units, files+candidates.Table, candidates.Key),
		add(products, files+candidates.Table, candidates.Entity),
		add(products, files+listed.Table, listed.Key))
	for name, level := range decl.Levels {
		unit := name == "unit" || name == "sample"
		e = errors.Join(e, add(units || !unit, level.File, level.Key), add(units, level.File, level.Unit),
			add(products, level.File, level.Columns["product"]), add(true, level.File, level.Columns["text"]))
	}
	if e != nil {
		return e
	}
	for _, gone := range x.a.Excluded {
		if units {
			r.add(gone.Key)
		}
		if products {
			r.add(gone.Product)
		}
	}
	if !s.FileNames {
		for _, f := range c.runs[id].ReferenceFiles {
			r.add(f.Path)
			r.add(path.Base(f.Path))
		}
		for _, f := range c.runs[id].Files {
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

// holes finds a product or month that lacks only a few entries of an otherwise
// full table. The published keys, or their number, would give them away.
func holes(keys []string, labels func(string) (string, string), k int) bool {
	products, months := map[string]int{}, map[string]int{}
	for _, key := range keys {
		p, m := labels(key)
		products[p]++
		months[m]++
	}
	few := func(counts map[string]int, full int) bool {
		for _, n := range counts {
			if n < full && full-n < k {
				return true
			}
		}
		return false
	}
	return few(products, len(months)) || few(months, len(products))
}

// totals returns the counts of an audit check that a share may publish.
func totals(ch audit.Check) map[string]int {
	out := map[string]int{}
	for _, name := range []string{"candidates", "included", "excluded", "expected", "actual", "rows"} {
		if n, ok := ch.Counts[name]; ok {
			out[name] = n
		}
	}
	return out
}

// specification names a model so that two different ones never look the same. It
// holds declared settings only, and nothing that was counted.
func specification(s estmodel.Settings) string {
	out := s.Engine + ": " + s.Outcome + " ~ " + strings.Join(s.Terms, " + ") + " | " + strings.Join(s.FixedEffects, " + ") + " | " + s.Inference.SEType
	if s.Inference.Cluster != nil {
		out += "(" + *s.Inference.Cluster + ")"
	}
	if s.Weights != nil {
		out += " | weights " + string(storage.JSON(s.Weights))
	}
	if s.Products != "" {
		out += " | " + s.Products
	}
	return out
}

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

// manner is how a field is looked for in what a share holds.
type manner int

const (
	ours   manner = iota // no person typed it
	remark               // a title, a label, an answer
	body                 // a reason, a diagnosis, a draft
)

// What a draft holds, an editor that was left open and a retelling have fields with
// names of their own, and all of them were typed.
const (
	draft  = "draft"
	retold = "retold"
)

// typed tells about a field of the record x. in is the field around x, or around the
// list that x is in.
func typed(in, field string, x object) manner {
	told := in == retold
	switch field {
	case "reason", "reopen_condition", "error", "message": // decisions, proposals, refusals, jobs
		return body
	case "removed", "added": // the passages of a note in a withdrawal
		if in == "edit" {
			return body
		}
	case "note", "title", "goal", // selections, permissions, todos, tasks
		"basis", "missing_evidence", // judgments
		"changes", "exceptions", "open", "next", "purpose", // handbacks, proposals
		"failing_step", "hypothesis_outcome", "tool_outcome": // decisions about a trial
		told = true
	case "text": // of a note, an input or a reply. A task also names the column of the texts.
		told = told || x["record"] == nil && in != "fields" // beside a record it is an excerpt
	case "question": // the first message of a discussion. Elsewhere it is one of ours.
		told = told || in == "request"
	case "label": // of a proposal. Elsewhere it is one of our names, or a product.
		told = told || x["purpose"] != nil
	case "scope": // of a mainline. Elsewhere it is one of our words.
		told = told || in == "mainline" || x["schema"] == "ariadne.mainline/v1"
	case "original", "change", "conditions", "affected", "acceptance", "exception": // a revision of a trial
		told = told || x["decision_ref"] != nil
	}
	switch {
	case in == draft:
		return body
	case told:
		return remark
	}
	return ours
}

// messages restricts what a person typed into a record, and diagnostics. It reads
// embedded records and JSONL as well. Published projections never supply the list
// of restricted values.
func (r *restrictions) messages(data []byte) {
	var visit func(string, any)
	visit = func(in string, v any) {
		switch x := v.(type) {
		case object:
			for field, item := range x {
				if field == "columns" {
					continue // where a table keeps what, in its own names
				}
				switch typed(in, field, x) {
				case body:
					each(item, r.say)
				case remark:
					each(item, r.name)
				}
				switch {
				case in == draft || in == retold:
					field = in
				case field == "retell":
					field = retold
				case field == "content" && x["draft_id"] != nil || field == "fields" && x["surface"] != nil:
					field = draft
				}
				visit(field, item)
			}
		case []any:
			for _, item := range x {
				visit(in, item)
			}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var v any
		if dec.Decode(&v) != nil {
			return
		}
		visit("", v)
	}
}

// each hands on a text or those of a list.
func each(v any, say func(string)) {
	switch x := v.(type) {
	case string:
		say(x)
	case []any:
		for _, item := range x {
			if s, ok := item.(string); ok {
				say(s)
			}
		}
	}
}

// passages restricts what a decision took over from a note and what it replaced.
// Both are only in the notes until somebody withdraws the decision. That holds for
// one that stays behind too, whichever of its copies is there.
func (r *restrictions) passages(c *catalog, f source) error {
	var in decisions.Intent
	if f.via == "intent" {
		json.Unmarshal(f.data, &in)
	} else {
		json.Unmarshal(f.data, &in.Decision)
	}
	x := in.Decision
	if x.Text == nil {
		return nil
	}
	cut := func(k decisions.NoteKey, version, start, end int) error {
		if version == 0 {
			return nil // there was no note yet
		}
		name := decisions.NoteFile(x.Study, k.Branch, k.Node, version)
		f, there := c.files["workspace/"+name]
		if !there {
			f = c.aside["workspace/"+name]
		}
		var note struct{ Text string }
		json.Unmarshal(f.data, &note)
		text := []rune(note.Text)
		// Another text than the one that the decision was made from hides the words,
		// or is what they were put into.
		same := slices.ContainsFunc(x.Inputs, func(r decisions.Ref) bool {
			return r.Kind == "note" && r.File == name && r.SHA256 == estmodel.SHA(f.data)
		})
		if !same || start < 0 || end < start || end > len(text) {
			return fail(Unclassified, "workspace/"+name)
		}
		r.say(string(text[start:end]))
		return nil
	}
	t := x.Text
	if e := cut(t.SourceNote, t.SourceVersion, t.SourceStart, t.SourceEnd); e != nil {
		return e
	}
	return cut(t.TargetNote, t.TargetBaseVersion, t.TargetStart, t.TargetEnd)
}

// The verified models and comparison bytes are immutable. Computing
// disclosure policy below requires no file access or execution.
func (s *snapshot) share(c *catalog, models []checked, q Request) error {
	r := newRestrictions()
	s.restrictions = r
	settings := q.Settings
	var tables [][]byte
	pending := map[string]int{}
	var made []object
	r.messages(c.unsaid)
	for _, p := range slices.Sorted(maps.Keys(c.files)) {
		f := c.files[p]
		if !settings.FileNames && f.via != "generated" {
			r.add(path.Base(p))
		}
		switch f.class {
		case Archive, Raw, Script, Receipt, Comparison:
			// Runs, and what was computed from them, hold nothing that was typed.
		case Proposal, PreviewFile:
			// Source and preview copies include declarations with column
			// maps. Only parse the proposal and preview records as messages.
			if f.schema != "" {
				r.messages(f.data)
			}
		default: // also what never leaves the workspace
			r.messages(f.data)
		}
		if f.via == "decision" || f.via == "intent" {
			if e := r.passages(c, f); e != nil {
				return e
			}
		}
		switch f.class {
		case Comparison:
			if f.via != "table" {
				continue
			}
			var h struct{ Schema string }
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
			var v struct{ Kind, At string }
			if json.Unmarshal(f.data, &v) != nil || !slices.Contains([]string{"adopt_exception", "adopt_text", "mainline", "defer", "reject", "withdraw"}, v.Kind) {
				return fail(Invalid, "decision")
			}
			if _, e := time.Parse(time.RFC3339Nano, v.At); e != nil {
				return fail(Invalid, "decision.at")
			}
			made = append(made, object{"kind": v.Kind, "at": v.At})
		case Pending:
			pending["authorization"]++
		}
	}
	// Compare the whole release, including when no sequence table was saved.
	union := map[string]bool{}
	for _, x := range models {
		m, a := x.model, x.a
		for _, key := range m.Keys {
			union[key] = true
		}
		if holes(m.Keys, a.Labels, settings.SmallCellK) {
			r.suppress = true
		}
		for _, ch := range a.Checks {
			for _, n := range append(slices.Collect(maps.Values(totals(ch))), len(ch.Items)) {
				if n > 0 && n < settings.SmallCellK {
					r.suppress = true
				}
			}
		}
		if m.Report.N < settings.SmallCellK || m.Report.Inference.Groups != nil && *m.Report.Inference.Groups < settings.SmallCellK {
			r.suppress = true
		}
	}
	if holes(slices.Collect(maps.Keys(union)), func(key string) (string, string) {
		for _, x := range models {
			if p, m := x.a.Labels(key); p != "" {
				return p, m
			}
		}
		return "", ""
	}, settings.SmallCellK) {
		r.suppress = true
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
	for _, x := range models {
		if e := r.collect(c, x, settings); e != nil {
			return e
		}
	}
	s.Documents = map[string]json.RawMessage{}
	add := func(p string, v any, cl Class) {
		b := storage.JSON(v)
		s.Documents[p] = b
		s.members[p] = b
		s.Items = append(s.Items, Item{p, cl, estmodel.SHA(b), Include, Selected})
	}
	names := map[string]int{}
	for i, x := range models {
		names[x.model.Run] = i
	}
	// boundary states what the named runs cover, and which classes of evidence
	// behind them the reader does not get. Published classes are not missing.
	boundary := func(name string, runs []string, published ...Class) {
		b := Boundary{Conclusion: name, Study: q.Study, Runs: []Scope{}, Omitted: []Omission{}}
		on := map[ref]bool{}
		for _, id := range runs {
			i, ok := names[id]
			if !ok {
				continue
			}
			m := models[i].model
			b.Runs = append(b.Runs, Scope{fmt.Sprintf("run-%d", i+1), c.decl[id].Branch.ID, m.Expected.Sample, specification(m.Expected)})
			maps.Copy(on, c.depends(id))
		}
		same := func(field func(Scope) string) string {
			for _, x := range b.Runs {
				if field(x) != field(b.Runs[0]) {
					return ""
				}
			}
			if len(b.Runs) == 0 {
				return ""
			}
			return field(b.Runs[0])
		}
		b.Branch = same(func(x Scope) string { return x.Branch })
		b.Sample = same(func(x Scope) string { return x.Sample })
		b.Model = same(func(x Scope) string { return x.Model })
		counts := map[Class]int{}
		for p, f := range c.files {
			if (on[f.member(p)] || p == "runs/RECEIPTS.jsonl") && !slices.Contains(published, f.class) {
				counts[f.class]++
			}
		}
		for _, class := range slices.Sorted(maps.Keys(counts)) {
			o := Omission{Class: class}
			if n := counts[class]; !r.suppress {
				o.Count = &n
			}
			b.Omitted = append(b.Omitted, o)
		}
		if r.suppress {
			b.Reason = SmallCell
		}
		s.Boundary = append(s.Boundary, b)
	}
	released := []Class{}
	if settings.Scripts {
		released = append(released, Script)
	}
	doc := object{"question": q.Question, "decisions": made}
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
				checks = append(checks, object{"kind": ch.Kind, "status": ch.Status, "total": totals(ch), "mismatches": len(ch.Items)})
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
		boundary(name, []string{m.Run}, released...)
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
		boundary(name, tableRuns(b), append(released, Comparison)...)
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
