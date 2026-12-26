package branch

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

type Base struct {
	Run            string `json:"run"`
	RunSHA256      string `json:"run_sha256"`
	ManifestSHA256 string `json:"manifest_sha256"`
	LeversSHA256   string `json:"levers_sha256"`
	LineageSHA256  string `json:"lineage_sha256"`
	Branch         string `json:"branch"`
}
type Levers struct {
	Schema  string          `json:"schema"`
	Study   string          `json:"study"`
	Step    string          `json:"step"`
	Stage   int             `json:"stage"`
	Preview *PreviewCommand `json:"preview,omitempty"`
	GapExit int             `json:"gap_exit"`
	Batch   *Batch          `json:"batch,omitempty"`
	Levers  []Lever         `json:"levers"`
}

// ReadLevers reads levers.json for everybody who needs it, and tells whether it names a
// stage. Levers of a model that name none are in no stage, all others are in the first.
func ReadLevers(raw []byte) (l Levers, staged bool, e error) {
	fields, e := studydecl.DecodeUnique(raw, &l)
	if e != nil {
		return Levers{}, false, e
	}
	top, _ := fields.(map[string]any)
	if staged = top["stage"] != nil; !staged && l.turnsModel() {
		l.Stage = -1
	}
	return l, staged, nil
}

type PreviewCommand struct {
	Append  []string `json:"append"`
	Outputs []string `json:"outputs"`
}
type Batch struct {
	Flag  string   `json:"flag"`
	File  string   `json:"file"`
	Units []string `json:"units"`
}
type Lever struct {
	ID       string           `json:"id"`
	Label    string           `json:"label"`
	Kind     string           `json:"kind"`
	Position int              `json:"position,omitempty"`
	Domain   string           `json:"domain,omitempty"`
	Flag     string           `json:"flag,omitempty"`
	Rule     string           `json:"rule,omitempty"`
	Default  string           `json:"default,omitempty"`
	Values   map[string]Value `json:"values,omitempty"`
}
type Value struct {
	Argv              Argument          `json:"argv,omitzero"`
	Rule              *lineage.Rule     `json:"rule,omitempty"`
	Label             string            `json:"label,omitempty"`
	MembershipColumns map[string]string `json:"membership_columns,omitempty"`
	File              string            `json:"file,omitempty"`
}

// Argument is the one word that a value puts into the command. A lever of a model
// declares it as a list.
type Argument struct {
	Word string
	List bool
}

func (a *Argument) UnmarshalJSON(raw []byte) error {
	*a = Argument{}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		return json.Unmarshal(raw, &a.Word)
	}
	if list == nil {
		return nil
	}
	if len(list) != 1 {
		return fmt.Errorf("%w: argv 只能有一个值", ErrInvalid)
	}
	*a = Argument{list[0], true}
	return nil
}
func (a Argument) MarshalJSON() ([]byte, error) {
	if a.List {
		return json.Marshal([]string{a.Word})
	}
	return json.Marshal(a.Word)
}

type row map[string]string
type table map[string]row
type tables map[string]table
type baseData struct {
	Base
	manifest        baseline.Manifest
	decl            lineage.Declaration
	declarationFile string
	files           map[string][]byte
	commands        Levers
	levers          map[string]Lever
	sets            map[string][]string
	values          map[string]string
	data            tables
	columns         map[string][]string
	outputs         map[string]string
	status, ended   string
	origin          *baseline.Derivation // nil for a base that nobody derived
	history         *baseline.Derivation // origin with the changes of its own bases
	model           studydecl.ModelDecl  // read if there are levers of a model
}

// sheet is a table that names its columns. Its rows are kept only by a key.
type sheet struct {
	columns []string
	rows    int
	table   table
}

func parseCSV(b []byte, key string) (table, error) {
	s, e := readSheet(b, []string{key})
	if e != nil {
		return nil, e
	}
	return s.table, nil
}
func readSheet(raw []byte, key []string) (*sheet, error) { return readCells(raw, key, ',') }
func readTabs(raw []byte, key []string) (*sheet, error)  { return readCells(raw, key, '\t') }
func readCells(raw []byte, key []string, comma rune) (*sheet, error) {
	var r *csv.Reader
	if utf8.Valid(raw) {
		r = baseline.NewCSVReader(raw)
	}
	if r == nil {
		return nil, fmt.Errorf("%w: 编码或换行无效", ErrInvalid)
	}
	r.Comma = comma
	s := &sheet{table: table{}}
	var e error
	s.columns, e = r.Read()
	for _, k := range key {
		if e != nil || !slices.Contains(s.columns, k) {
			return nil, fmt.Errorf("%w: 需要键 %s", ErrInvalid, k)
		}
	}
	if e != nil {
		return nil, e
	}
	// A column can have any name, unlike what the workspace itself names.
	seen := map[string]bool{}
	for _, k := range s.columns {
		if strings.TrimSpace(k) == "" || seen[k] {
			return nil, fmt.Errorf("%w: 列名为空或重复", ErrInvalid)
		}
		seen[k] = true
	}
	for {
		cells, e := r.Read()
		if e == io.EOF {
			return s, nil
		}
		if e != nil {
			return nil, e
		}
		s.rows++
		if len(key) == 0 {
			continue
		}
		v := row{}
		for i, k := range s.columns {
			v[k] = cells[i]
		}
		id := v.id(key)
		if id == "" || s.table[id] != nil {
			return nil, fmt.Errorf("%w: 第 %d 行的键为空或重复", ErrInvalid, s.rows)
		}
		s.table[id] = v
	}
}

// id is empty if any part of the key is. Several parts stay apart as a list.
func (v row) id(key []string) string {
	if len(key) == 1 {
		return v[key[0]]
	}
	var parts []string
	for _, k := range key {
		if v[k] == "" {
			return ""
		}
		parts = append(parts, v[k])
	}
	return string(encode(parts))
}
func unique(keys []string) bool {
	seen := map[string]bool{}
	for _, s := range keys {
		if !valid(s) || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}
func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// base loads a run that new work may start from.
func (d *Dispatcher) base(id string) (*baseData, error) {
	b, e := d.pastBase(id)
	if e == nil {
		e = d.fit(b)
	}
	if e != nil {
		return nil, e
	}
	return b, nil
}

// fit reports whether new work may start from this base. Work that is already
// recorded or running never asks: it is read, recovered and repeated as it was
// even if its base has been quarantined since.
//
// The archive of a derived run says succeeded before the comparison with its
// preview, and still does after a quarantine. Only the workspace knows.
func (d *Dispatcher) fit(b *baseData) error {
	e := d.CheckQuarantine(b.Run)
	if e == nil && b.origin != nil {
		var ours bool
		if ours, e = d.made(b.origin); e == nil && ours {
			e = d.CheckRunEvidence(b.Run, b.RunSHA256, b.status, b.origin)
		}
		if e == nil {
			e = d.checkAncestors(b.origin)
		}
	}
	if e != nil {
		return fmt.Errorf("%w: %w", ErrStale, e)
	}
	return nil
}

// made reports whether this workspace dispatched a run. Any trace that is left
// tells, and one that cannot be read refuses. Without a trace the run was made
// elsewhere, and nothing here can speak for or against it.
func (d *Dispatcher) made(x *baseline.Derivation) (bool, error) {
	if !valid(x.Authorization) || !valid(x.RequestID) {
		return false, ErrInvalid
	}
	if _, e := d.work.Lstat("authorizations/" + x.Authorization); !errors.Is(e, os.ErrNotExist) {
		return e == nil, e
	}
	b, e := readJSON[Binding](d.work, Binding{RequestID: x.RequestID}.registration())
	if e == nil && b.matches(x) {
		return true, nil
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	matches := func(j *jobs.Job) bool {
		run, e := decodeRun(j)
		return e == nil && j.Kind == "run" && run.matches(x)
	}
	id := jobs.ID(x.RequestID)
	j, e := d.store().Get(id)
	if e == nil && matches(j) {
		return true, nil
	}
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return false, e
	}
	// The job is lost, or it says something else. Its events were written first.
	events, e := d.store().Read(&jobs.Cursor{})
	if e != nil {
		return false, e
	}
	for _, v := range events {
		if v.JobID != id {
			continue
		}
		var was jobs.Job
		if e = json.Unmarshal(v.Data, &was); e != nil {
			return false, fmt.Errorf("%w: %w", jobs.ErrUnverified, e)
		}
		if matches(&was) {
			return true, nil
		}
	}
	return false, nil
}

// A run repeats the scripts and the rules of every run that it descends from.
// An ancestor that is no longer in the archive cannot be followed further.
func (d *Dispatcher) checkAncestors(x *baseline.Derivation) error {
	for x != nil {
		if e := d.CheckQuarantine(x.BaseRun); e != nil {
			return e
		}
		v, e := baseline.OpenVerified(filepath.Join(d.runs.Name(), x.BaseRun))
		if e != nil {
			return nil
		}
		same := v.RunSHA256() == x.BaseRunSHA256
		x = v.Record.Derivation
		v.Close()
		if !same {
			return nil
		}
	}
	return nil
}

// pastBase loads a base and checks its content only.
func (d *Dispatcher) pastBase(id string) (*baseData, error) {
	if !valid(id) {
		return nil, ErrInvalid
	}
	dir := filepath.Join(d.runs.Name(), id)
	v, e := baseline.OpenVerified(dir)
	if e != nil {
		return nil, fmt.Errorf("%w: %v", ErrStale, e)
	}
	defer v.Close()
	return load(v, lineage.Open(dir))
}

// load reads a base from its archive alone.
func load(v *baseline.VerifiedRun, r *lineage.Run) (*baseData, error) {
	if !r.Eligibility.OK() {
		return nil, lineage.ErrIneligible
	}
	b := &baseData{Base: Base{Run: r.ID, RunSHA256: v.RunSHA256(), ManifestSHA256: v.Record.ManifestSHA256, Branch: r.Declaration.Branch.ID}, status: v.Record.Status, ended: v.Record.EndedAt, origin: v.Record.Derivation, manifest: v.Manifest, decl: *r.Declaration, files: map[string][]byte{}, data: tables{}, columns: map[string][]string{}, outputs: map[string]string{}, levers: map[string]Lever{}, values: map[string]string{}, sets: map[string][]string{}}
	if b.manifest.Spec == nil {
		return nil, ErrInvalid
	}
	for _, f := range v.Record.Files {
		data, e := v.Evidence("evidence/files/" + f.Path)
		if e != nil || hash(data) != f.SHA256 {
			return nil, ErrStale
		}
		b.files[f.Path] = data
		if f.Role == "support" {
			if strings.HasSuffix(f.Path, ".lineage.json") {
				b.declarationFile = f.Path
				b.LineageSHA256 = f.SHA256
			}
			if f.Path == "levers.json" {
				b.LeversSHA256 = f.SHA256
			}
		}
	}
	for _, o := range v.Record.Outputs {
		b.outputs[o.Path] = o.SHA256
	}
	if b.LeversSHA256 == "" || len(b.files) != len(v.Manifest.Files) {
		return nil, fmt.Errorf("%w: 缺少 levers.json 或登记来源", ErrInvalid)
	}
	for _, level := range []string{"unit", "sample", "membership", "record"} {
		spec := b.decl.Levels[level]
		if spec.File == "" && level == "record" {
			continue
		}
		data, e := v.Evidence(spec.File)
		if e != nil {
			return nil, e
		}
		s, e := readSheet(data, []string{spec.Key})
		if e != nil {
			return nil, e
		}
		b.data[level], b.columns[level] = s.table, s.columns
	}
	if e := b.parseLevers(); e != nil {
		return nil, fmt.Errorf("%w: levers.json: %v", ErrInvalid, e)
	}
	b.history = Inherited(v)
	return b, nil
}

// Reject shadowed settings before decoding into a struct (where the last
// occurrence would otherwise silently override the first).
func distinctKeys(dec *json.Decoder) bool {
	t, e := dec.Token()
	if e != nil {
		return false
	}
	if t != json.Delim('{') && t != json.Delim('[') {
		return true
	}
	seen := map[string]bool{}
	for dec.More() {
		if t == json.Delim('{') {
			k, e := dec.Token()
			if e != nil || seen[k.(string)] {
				return false
			}
			seen[k.(string)] = true
		}
		if !distinctKeys(dec) {
			return false
		}
	}
	_, e = dec.Token()
	return e == nil
}

// exact decodes the fields of x from what another program wrote. The decoder
// alone also takes a repeated name, another case of it and a number in quotes.
// Fields that x marks with omitempty may be absent.
func exact(raw []byte, x any) error {
	if !utf8.Valid(raw) || !json.Valid(raw) || !distinctKeys(json.NewDecoder(bytes.NewReader(raw))) || json.Unmarshal(raw, x) != nil || !says(tree(raw), tree(encode(x))) {
		return ErrInvalid
	}
	return nil
}
func tree(raw []byte) (v any) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if e := dec.Decode(&v); e != nil {
		panic(e) // only valid JSON is given
	}
	return v
}

// says reports whether got has everything in want. It can have more.
func says(got, want any) bool {
	switch want := want.(type) {
	case map[string]any:
		got, ok := got.(map[string]any)
		for name, v := range want {
			ok = ok && got[name] != nil && says(got[name], v)
			for other := range got {
				ok = ok && (other == name || !strings.EqualFold(other, name))
			}
		}
		return ok
	case []any:
		got, ok := got.([]any)
		return ok && slices.EqualFunc(got, want, says)
	}
	return got == want
}

// flagValue handles both --name value and --name=value. The width
// tells the argv rewriter exactly which arguments belong to this flag.
func flagValue(argv []string, i int) (name, value string, width int) {
	name, value, joined := strings.Cut(argv[i], "=")
	if joined || i+1 == len(argv) {
		return name, value, 1
	}
	return name, argv[i+1], 2
}

func (b *baseData) parseLevers() error {
	raw := b.files["levers.json"]
	l := &b.commands
	if !utf8.Valid(raw) {
		return ErrInvalid
	}
	_, staged, e := ReadLevers(raw)
	if e != nil {
		return e
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if e = dec.Decode(l); e != nil {
		return e
	}
	if !staged {
		return ErrInvalid
	}
	step := b.manifest.Steps[0]
	if l.Schema != "ariadne.levers/v1" || l.Study != b.decl.Study.ID || l.Step != step.Name || l.Stage < 0 || l.Stage >= len(step.Pipeline) || l.GapExit < 1 || l.GapExit > 255 || len(l.Levers) == 0 {
		return ErrInvalid
	}
	if p := l.Preview; p != nil {
		if len(p.Append) == 0 || len(p.Outputs) == 0 {
			return ErrInvalid
		}
		seen := map[string]bool{}
		for _, file := range p.Outputs {
			if !slices.Contains(step.Outputs, file) || seen[file] {
				return ErrInvalid
			}
			seen[file] = true
		}
		for _, k := range []string{"membership", "unit", "sample"} {
			if !seen[strings.TrimPrefix(b.decl.Levels[k].File, "outputs/")] {
				return ErrInvalid
			}
		}
	}
	flags := map[string]bool{}
	if batch := l.Batch; batch != nil {
		if b.files[batch.File] == nil || !strings.HasPrefix(batch.Flag, "--") || len(batch.Units) == 0 || !unique(batch.Units) {
			return ErrInvalid
		}
		if batch.overlaps(b.data["unit"]) != "" {
			return ErrInvalid
		}
		flags[batch.Flag] = true
	}
	if l.turnsModel() {
		if e = b.readModel(); e != nil {
			return e
		}
	}
	argv := step.Pipeline[l.Stage]
	positions := map[int]bool{}
	for _, x := range l.Levers {
		if b.levers[x.ID].ID != "" || strings.TrimSpace(x.Label) == "" && x.Kind != scopeModel {
			return ErrInvalid
		}
		b.levers[x.ID] = x
		for id, v := range x.Values {
			if !valid(id) || v.File != "" && b.files[v.File] == nil || v.Argv.List != (x.Kind == scopeModel) {
				return ErrInvalid
			}
			for k, val := range v.MembershipColumns {
				if x.Kind != "option" || k != "label_state" || val == "" {
					return ErrInvalid
				}
			}
		}
		switch x.Kind {
		case "enum":
			if x.ID != "dedupe" || x.Position <= 0 || x.Position >= len(argv) || positions[x.Position] {
				return ErrInvalid
			}
			positions[x.Position] = true
			seen := map[string]bool{}
			for key, v := range x.Values {
				if seen[v.Argv.Word] || v.Rule == nil || !slices.Contains([]string{"text", "all", "user", "exclude"}, v.Argv.Word) {
					return ErrInvalid
				}
				for _, s := range []string{v.Rule.Label, v.Rule.Dedupe, v.Rule.Weights, v.Rule.Missing, v.Rule.Threshold, v.Rule.Restore} {
					if strings.TrimSpace(s) == "" {
						return ErrInvalid
					}
				}
				seen[v.Argv.Word] = true
				if v.Argv.Word == argv[x.Position] {
					b.values[x.ID] = key
				}
			}
			if b.values[x.ID] == "" {
				return ErrInvalid
			}
		case "set", "option", scopeModel:
			if flags[x.Flag] || !whole(x.Flag) {
				return ErrInvalid
			}
			flags[x.Flag] = true
			if x.Kind == scopeModel {
				if e = b.parseModel(x, argv, positions); e != nil {
					return e
				}
				continue
			}
			if x.Kind == "set" {
				domain := map[string]string{"restore": "unit", "restore_record": "record", "exclude_product": "product"}[x.ID]
				if domain == "" || domain != x.Domain || x.ID == "restore" && x.Rule != "all" || x.ID != "restore" && x.Rule != "" {
					return ErrInvalid
				}
			} else {
				if _, ok := x.Values[x.Default]; !ok || x.ID != "definition" {
					return ErrInvalid
				}
				b.values[x.ID] = x.Default
			}
			for i := 1; i < len(argv); i++ {
				if flag, value, width := flagValue(argv, i); flag == x.Flag {
					i += width - 1
					if !valid(value) {
						return ErrInvalid
					}
					if x.Kind == "set" {
						b.sets[x.ID] = append(b.sets[x.ID], value)
					} else {
						if _, ok := x.Values[value]; !ok || b.values[x.ID] != x.Default || value == x.Default {
							return ErrInvalid
						}
						b.values[x.ID] = value
					}
				}
			}
			if !unique(b.sets[x.ID]) {
				return ErrInvalid
			}
			slices.Sort(b.sets[x.ID])
		default:
			return ErrInvalid
		}
	}
	// A script can accept abbreviated long options. Only the full declared
	// names are unambiguous to both the proposal and the argv rewriter.
	names := []string{}
	for _, lever := range l.Levers {
		names = append(names, lever.Flag)
	}
	for _, arg := range argv[1:] {
		flag, _, _ := strings.Cut(arg, "=")
		if whole := short(flag, names); whole != "" && !flags[flag] {
			return fmt.Errorf("%w: argv 参数 %q 可能是 %q 的缩写，请使用完整旗标", ErrInvalid, arg, whole)
		}
	}
	if l.Preview != nil {
		for _, arg := range l.Preview.Append {
			flag, _, _ := strings.Cut(arg, "=")
			if arg == "" || flags[flag] {
				return ErrInvalid
			}
		}
	}
	if x, ok := b.levers["restore"]; ok && b.rule(x.Rule) == nil {
		return ErrInvalid
	}
	return nil
}

// overlaps names a unit that a batch would add and the data already have.
func (x *Batch) overlaps(units table) string {
	for _, k := range x.Units {
		if units[k] != nil {
			return k
		}
	}
	return ""
}
func (b *baseData) rule(argv string) *lineage.Rule {
	for _, v := range b.levers["dedupe"].Values {
		if v.Argv.Word == argv {
			return v.Rule
		}
	}
	return nil
}
func (b *baseData) col(level, k string) string {
	spec := b.decl.Levels[level]
	if k == "unit" && spec.Unit != "" {
		return spec.Unit
	}
	if k == "label_state" && spec.Columns[k] == "" {
		return "label_state"
	}
	return spec.Columns[k]
}
func (b *baseData) get(data tables, level, id, k string) string {
	return data[level][id][b.col(level, k)]
}
func (b *baseData) member(key, k string) string { return b.get(b.data, "membership", key, k) }

// The pipeline consumes the product key of <product>-YYYY-MM, not
// the display name in the product column.
func (b *baseData) product(unit string) string {
	if b.data["unit"][unit] == nil {
		return ""
	}
	key, _, _ := strings.Cut(unit, "-")
	return key
}
