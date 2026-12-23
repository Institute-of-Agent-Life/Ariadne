package explain

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Levels of a sample, in the order in which they are checked.
const (
	RecordLevel = "record"
	UnitLevel   = "unit"
	SampleLevel = "sample"
)

// Exit is a key that left, with every reason that was written for it.
type Exit struct {
	Key     string   `json:"key"`
	Reasons []string `json:"reasons"`
}

// Step is one confirmed step of the way into the sample.
type Step struct {
	ID     string `json:"id"`
	Rule   string `json:"rule"`
	Level  string `json:"level"`
	In     int    `json:"in"`
	Out    int    `json:"out"`
	Exited []Exit `json:"exited"`
	Added  []Exit `json:"added"`
}

// Overlap counts the exits for one combination of reasons.
type Overlap struct {
	Reasons []string `json:"reasons"`
	Count   int      `json:"count"`
}

// LevelCount keeps records, units and rows of the model apart.
type LevelCount struct {
	Level   string    `json:"level"`
	Initial int       `json:"initial"`
	Kept    int       `json:"kept"`
	Exits   int       `json:"exits"`   // keys, each counted once
	Reasons int       `json:"reasons"` // each reason of a key counted
	Overlap []Overlap `json:"overlap"`
	Note    string    `json:"note,omitempty"`
}

// Final is where one unit ended, and how to open its evidence.
type Final struct {
	Unit     lineage.Object `json:"unit"`
	InSample bool           `json:"in_sample"`
	Reason   string         `json:"reason,omitempty"`
	Missing  []string       `json:"missing,omitempty"`
}

// Upstream links the records to what an earlier selection kept.
type Upstream struct {
	State string `json:"state"` // linked or gap
	Gap   string `json:"gap,omitempty"`
	Steps []Step `json:"steps,omitempty"`
}

// Path is how records became the rows of the model.
type Path struct {
	State     string       `json:"state"` // verified or no_step_evidence
	Notice    string       `json:"notice,omitempty"`
	RunFailed bool         `json:"run_failed,omitempty"`
	Upstream  *Upstream    `json:"upstream,omitempty"`
	Steps     []Step       `json:"steps"`
	Counts    []LevelCount `json:"counts"`
	EmptyUnit []string     `json:"empty_unit"` // units that no kept record is in
	Excluded  []Exit       `json:"excluded"`   // records, with the reason in the member table
	Units     []Final      `json:"units"`
}

const (
	noStepEvidence = "no_step_evidence"
	noStepNotice   = "没有逐步证据，不能重建中间步骤"
	maxKeys        = 2_000_000
	maxSteps       = 1000
)

type flowRecord struct {
	Schema string `json:"schema"`
	Steps  []struct {
		ID      string  `json:"id"`
		Rule    string  `json:"rule"`
		Level   string  `json:"level"`
		In      string  `json:"in"`
		Out     string  `json:"out"`
		Hits    string  `json:"hits"`
		Added   string  `json:"added"`
		Weights *string `json:"weights"`
	} `json:"steps"`
	Maps []struct {
		From string `json:"from"`
		To   string `json:"to"`
		File string `json:"file"`
	} `json:"maps"`
}

// keyset is a list of different keys in the order of its file.
type keyset struct {
	list []string
	has  map[string]bool
}

func newKeyset(list []string) keyset {
	s := keyset{list: list, has: map[string]bool{}}
	for _, k := range list {
		s.has[k] = true
	}
	return s
}

// minus lists the keys that another set does not have.
func (s keyset) minus(o keyset) []string {
	out := []string{}
	for _, k := range s.list {
		if !o.has[k] {
			out = append(out, k)
		}
	}
	return out
}

// apart lists the keys that only one of two sets has.
func (s keyset) apart(o keyset) []string { return append(s.minus(o), o.minus(s)...) }

// inconsistent names the level, the step and the keys of the first difference.
func inconsistent(level, step string, keys []string) error {
	keys = slices.Clone(keys)
	slices.Sort(keys)
	keys = slices.Compact(keys)
	if len(keys) > 50 {
		keys = append(keys[:50], fmt.Sprintf("…(%d)", len(keys)))
	}
	return &Error{Code: "flow_inconsistent", Fields: append([]string{level, step}, keys...)}
}

// Flow follows the records of a run into its sample. Every list is compared with
// the lineage and the audit, and the first difference refuses the whole path.
func (s *Store) Flow(study refs.Study, run string) (*Path, error) {
	x, err := s.open(study, run)
	if err != nil {
		return nil, err
	}
	defer x.Close()
	entries, err := x.data.Entries()
	if err != nil {
		return nil, &Error{Code: "no_record_table", Fields: []string{err.Error()}}
	}
	units, err := x.data.Units()
	if err != nil {
		return nil, &Error{Code: "no_unit_table", Fields: []string{err.Error()}}
	}
	codes := map[string]bool{}
	for _, e := range entries {
		if !e.Kept {
			codes[e.ReasonCode] = true
		}
	}
	w := &walk{source: x, entries: entries, codes: codes, units: newKeyset(units), out: &Path{State: Verified, RunFailed: x.Record.Status != "succeeded",
		Steps: []Step{}, Counts: []LevelCount{}, EmptyUnit: []string{}, Excluded: []Exit{}, Units: []Final{}}}
	if err = w.finals(); err != nil {
		return nil, err
	}
	if !x.has(flowFile) {
		w.out.State, w.out.Notice = noStepEvidence, noStepNotice
	} else if err = w.follow(); err != nil {
		return nil, err
	}
	if w.out.Upstream, err = s.upstream(x, w.records); err != nil {
		return nil, err
	}
	return w.out, nil
}

type walk struct {
	*source
	entries []lineage.Entry
	codes   map[string]bool // reasons in the member table, for records that left
	records keyset
	units   keyset
	steps   flowRecord
	out     *Path
}

// finals lists what the member table and the audit say about the end, which is
// all there is without evidence of the steps.
func (w *walk) finals() error {
	list := []string{}
	kept := map[string]int{}
	for _, e := range w.entries {
		list = append(list, e.Key)
		if e.Kept {
			kept[e.Unit]++
		} else {
			w.out.Excluded = append(w.out.Excluded, Exit{e.Key, []string{e.ReasonCode}})
		}
	}
	w.records = newKeyset(list)
	why := map[string]audit.Exclusion{}
	for _, x := range w.audit.Excluded {
		why[x.Key] = x
	}
	for _, id := range w.units.list {
		u, err := w.data.Unit(id)
		if err != nil {
			return err
		}
		// The lineage compares the numerator and the denominator with the records.
		if len(u.Conflicts) > 0 {
			return inconsistent(UnitLevel, "lineage."+u.Conflicts[0].Check, append([]string{id}, u.Conflicts[0].Keys...))
		}
		if kept[id] == 0 {
			w.out.EmptyUnit = append(w.out.EmptyUnit, id)
		}
		x := why[id]
		_, sampled := slices.BinarySearch(w.audit.Keys, id)
		w.out.Units = append(w.out.Units, Final{lineage.Object{Kind: "unit", ID: id}, sampled, x.Reason, x.Missing})
	}
	return nil
}

// table reads a declared output with a header that has these columns once.
func (w *walk) table(step, file string, columns ...string) ([][]string, error) {
	bad := &Error{Code: "flow_invalid", Fields: []string{step, file}}
	if file == "" || !w.has(file) {
		return nil, bad
	}
	r, err := w.CSV("outputs/" + file)
	if err != nil || r == nil {
		return nil, bad
	}
	header, err := r.Read()
	if err != nil {
		return nil, bad
	}
	at := []int{}
	for _, c := range columns {
		i := slices.Index(header, c)
		if i < 0 || slices.Contains(header[i+1:], c) {
			return nil, bad
		}
		at = append(at, i)
	}
	out := [][]string{}
	rows, err := r.ReadAll()
	if err != nil || len(rows) > maxKeys {
		return nil, bad
	}
	for _, row := range rows {
		picked := []string{}
		for _, i := range at {
			picked = append(picked, row[i])
		}
		if !estmodel.Legible(picked[0]) {
			return nil, bad
		}
		out = append(out, picked)
	}
	return out, nil
}

func (w *walk) keys(step, file string) (keyset, error) {
	rows, err := w.table(step, file, "key")
	if err != nil {
		return keyset{}, err
	}
	list := []string{}
	for _, r := range rows {
		list = append(list, r[0])
	}
	s := newKeyset(list)
	if len(s.has) != len(list) {
		return s, &Error{Code: "flow_invalid", Fields: []string{step, file}}
	}
	return s, nil
}

// reasons reads why keys left or came. A key can be listed with several reasons
// in one row, or in several rows.
func (w *walk) reasons(step, file string) (map[string][]string, keyset, error) {
	out, list := map[string][]string{}, []string{}
	rows, err := w.table(step, file, "key", "reason")
	if err != nil {
		return nil, keyset{}, err
	}
	for _, r := range rows {
		if out[r[0]] == nil {
			list = append(list, r[0])
		}
		for _, reason := range strings.Split(r[1], "|") {
			if !estmodel.Legible(reason) {
				return nil, keyset{}, inconsistent("reason", step, []string{r[0]})
			}
			if !slices.Contains(out[r[0]], reason) {
				out[r[0]] = append(out[r[0]], reason)
			}
		}
	}
	return out, newKeyset(list), nil
}

func (w *walk) follow() error {
	raw, err := estmodel.File(w.VerifiedRun, "output", flowFile)
	if err != nil {
		return err
	}
	if _, err = contrast.DecodeUnique(raw, &w.steps); err != nil || w.steps.Schema != "ariadne.flow/v1" || len(w.steps.Steps) > maxSteps || len(w.steps.Maps) != 2 {
		return &Error{Code: "flow_invalid", Fields: []string{flowFile}}
	}
	order, seen := []string{RecordLevel, UnitLevel, SampleLevel}, map[string]bool{}
	last := 0
	for _, s := range w.steps.Steps {
		at := slices.Index(order, s.Level)
		if at < last || !estmodel.Legible(s.ID) || !estmodel.Legible(s.Rule) || seen[s.ID] {
			return &Error{Code: "flow_invalid", Fields: []string{flowFile, s.ID}}
		}
		last, seen[s.ID] = at, true
	}
	kept := []string{}
	for _, e := range w.entries {
		if e.Kept {
			kept = append(kept, e.Key)
		}
	}
	if err = w.level(RecordLevel, w.records, newKeyset(kept)); err != nil {
		return err
	}
	mapped, err := w.recordMap()
	if err != nil {
		return err
	}
	if err = w.level(UnitLevel, mapped, w.units); err != nil {
		return err
	}
	sampled, err := w.sampleMap()
	if err != nil {
		return err
	}
	return w.level(SampleLevel, w.units, sampled)
}

// level checks the steps between two sets that are known from elsewhere.
func (w *walk) level(level string, initial, final keyset) error {
	at := initial
	count := LevelCount{Level: level, Initial: len(initial.list), Kept: len(final.list), Overlap: []Overlap{}}
	left := map[string][]string{}
	all := initial // and what came in on the way
	weights := map[string]*big.Rat{}
	for _, s := range w.steps.Steps {
		if s.Level != level {
			continue
		}
		in, err := w.keys(s.ID, s.In)
		if err != nil {
			return err
		}
		if d := in.apart(at); len(d) > 0 {
			return inconsistent(level, s.ID, d)
		}
		out, err := w.keys(s.ID, s.Out)
		if err != nil {
			return err
		}
		step := Step{ID: s.ID, Rule: s.Rule, Level: level, In: len(in.list), Out: len(out.list), Exited: []Exit{}, Added: []Exit{}}
		why, listed, err := w.reasons(s.ID, s.Hits)
		if err != nil {
			return err
		}
		exits := newKeyset(in.minus(out))
		if d := exits.apart(listed); len(d) > 0 {
			return inconsistent(level, s.ID, d)
		}
		// The table has only the last reason of a record that left more than once, but
		// every reason has to be one that it knows.
		if level == RecordLevel {
			unknown := slices.DeleteFunc(slices.Clone(exits.list), func(k string) bool {
				return !slices.ContainsFunc(why[k], func(r string) bool { return !w.codes[r] })
			})
			if len(unknown) > 0 {
				return inconsistent(level, s.ID, unknown)
			}
		}
		for _, k := range exits.list {
			step.Exited = append(step.Exited, Exit{k, why[k]})
			left[k] = why[k]
		}
		added := newKeyset(out.minus(in))
		came, named := map[string][]string{}, newKeyset(nil)
		if s.Added != "" {
			if came, named, err = w.reasons(s.ID, s.Added); err != nil {
				return err
			}
		}
		if d := added.apart(named); len(d) > 0 {
			return inconsistent(level, s.ID, d)
		}
		for _, k := range added.list {
			step.Added = append(step.Added, Exit{k, came[k]})
			delete(left, k)
			if !all.has[k] {
				all = newKeyset(append(slices.Clone(all.list), k))
			}
		}
		if s.Weights != nil {
			if err = w.weigh(level, s.ID, *s.Weights, in, weights); err != nil {
				return err
			}
		}
		w.out.Steps = append(w.out.Steps, step)
		at = out
	}
	if d := at.apart(final); len(d) > 0 {
		return inconsistent(level, "retained", d)
	}
	if level == RecordLevel {
		if err := w.members(left, weights); err != nil {
			return err
		}
	}
	count.add(all, left)
	w.out.Counts = append(w.out.Counts, count)
	return nil
}

// weigh follows the weight of every key from step to step.
func (w *walk) weigh(level, step, file string, in keyset, weights map[string]*big.Rat) error {
	rows, err := w.table(step, file, "key", "before", "after")
	if err != nil {
		return err
	}
	list, off := []string{}, []string{}
	for _, r := range rows {
		before, a := rational(r[1])
		after, b := rational(r[2])
		if !a || !b {
			return inconsistent(level, step, []string{r[0]})
		}
		if last := weights[r[0]]; last != nil && last.Cmp(before) != 0 {
			off = append(off, r[0])
		}
		list, weights[r[0]] = append(list, r[0]), after
	}
	if s := newKeyset(list); len(s.has) != len(list) {
		return &Error{Code: "flow_invalid", Fields: []string{step, file}}
	} else if off = append(off, s.apart(in)...); len(off) > 0 {
		return inconsistent(level, step, off)
	}
	return nil
}

// members compares the end of the record steps with the member table, both ways:
// the same records left, for the same reason, and all have the same weight.
func (w *walk) members(left map[string][]string, weights map[string]*big.Rat) error {
	reasons, off, gone := []string{}, []string{}, []string{}
	for _, e := range w.entries {
		if !e.Kept {
			gone = append(gone, e.Key)
		}
	}
	if d := newKeyset(gone).apart(newKeyset(slices.Collect(maps.Keys(left)))); len(d) > 0 {
		return inconsistent(RecordLevel, "exits", d)
	}
	for _, e := range w.entries {
		want := weights[e.Key]
		if want == nil {
			want = big.NewRat(0, 1)
			if e.Kept {
				want.SetInt64(1)
			}
		}
		if weight, ok := rational(e.Weight); !ok || want.Cmp(weight) != 0 || !e.Kept && want.Sign() != 0 {
			off = append(off, e.Key)
		}
		if !e.Kept && !slices.Contains(left[e.Key], e.ReasonCode) {
			reasons = append(reasons, e.Key)
		}
	}
	if len(reasons) > 0 {
		return inconsistent(RecordLevel, "reason", reasons)
	}
	if len(off) > 0 {
		return inconsistent(RecordLevel, "weight", off)
	}
	return nil
}

func (c *LevelCount) add(all keyset, left map[string][]string) {
	at := map[string]int{}
	for _, k := range all.list {
		reasons := slices.Sorted(slices.Values(left[k]))
		if len(reasons) == 0 {
			continue
		}
		c.Exits++
		c.Reasons += len(reasons)
		name := strings.Join(reasons, "|")
		i, ok := at[name]
		if !ok {
			i = len(c.Overlap)
			at[name] = i
			c.Overlap = append(c.Overlap, Overlap{Reasons: reasons})
		}
		c.Overlap[i].Count++
	}
	if c.Reasons != c.Exits {
		c.Note = fmt.Sprintf("各原因合计 %d，不重复的退出数为 %d；有的退出不止一个原因", c.Reasons, c.Exits)
	}
}

func (w *walk) mapping(from, to string) (string, error) {
	file := ""
	for _, m := range w.steps.Maps {
		if m.From == from && m.To == to {
			file = m.File
		}
	}
	if file == "" {
		return "", &Error{Code: "flow_invalid", Fields: []string{flowFile, "maps." + from + "." + to}}
	}
	return file, nil
}

// recordMap compares the unit and the weight of every record with the lineage,
// and returns the units.
func (w *walk) recordMap() (keyset, error) {
	const name = "record_to_unit"
	file, err := w.mapping(RecordLevel, UnitLevel)
	if err != nil {
		return keyset{}, err
	}
	rows, err := w.table(name, file, "record", "unit", "weight")
	if err != nil {
		return keyset{}, err
	}
	known := map[string]lineage.Entry{}
	for _, e := range w.entries {
		known[e.Key] = e
	}
	list, units, off, seen := []string{}, []string{}, []string{}, map[string]bool{}
	for _, r := range rows {
		e := known[r[0]]
		own, ok := rational(e.Weight)
		weight, valid := rational(r[2])
		if !ok || !valid || seen[r[0]] || e.Unit != r[1] || own.Cmp(weight) != 0 {
			off = append(off, r[0])
		}
		seen[r[0]] = true
		list = append(list, r[0])
	}
	if off = append(off, w.records.apart(newKeyset(list))...); len(off) > 0 {
		return keyset{}, inconsistent(RecordLevel, name, off)
	}
	seen = map[string]bool{}
	for _, e := range w.entries {
		if !seen[e.Unit] {
			seen[e.Unit], units = true, append(units, e.Unit)
		}
	}
	return newKeyset(units), nil
}

// sampleMap compares every pair with the product and the month that the lineage
// and the audit each give for the unit, so that two exchanged keys are found even
// if one of the two has them exchanged as well. It returns the units.
func (w *walk) sampleMap() (keyset, error) {
	const name = "unit_to_sample"
	file, err := w.mapping(UnitLevel, SampleLevel)
	if err != nil {
		return keyset{}, err
	}
	rows, err := w.table(name, file, "unit", "sample")
	if err != nil {
		return keyset{}, err
	}
	list, samples, twice, off := []string{}, []string{}, []string{}, []string{}
	units, from := map[string]bool{}, map[string]string{}
	for _, r := range rows {
		if other, taken := from[r[1]]; taken && other != r[0] {
			off = append(off, other, r[0])
		}
		from[r[1]] = r[0]
		if units[r[0]] {
			twice = append(twice, r[0])
		}
		units[r[0]] = true
		list, samples = append(list, r[0]), append(samples, r[1])
		u, err := w.data.Unit(r[0])
		product, month := w.audit.Labels(r[0])
		if err != nil || u.Product == nil || u.Time == nil || product == "" || *u.Product != product || *u.Time != month || r[1] != product+"-"+month {
			off = append(off, r[0])
		}
	}
	if len(twice) > 0 {
		return keyset{}, &Error{Code: "expansion_unsupported", Fields: twice}
	}
	if len(off) > 0 {
		return keyset{}, inconsistent(SampleLevel, name, off)
	}
	if d := newKeyset(samples).apart(newKeyset(w.audit.Keys)); len(d) > 0 {
		return keyset{}, inconsistent(SampleLevel, name, d)
	}
	return newKeyset(list), nil
}

// Roster is one step of an earlier selection, as it was kept at the time.
type Roster struct {
	ID, Rule string
	In, Out  []string
	Exited   []Exit
}

// Rosters returns the steps that led to an exported table, or an error when they
// are not kept. It stands for the package that keeps them.
type Rosters interface {
	Steps(study refs.Study, measurement refs.Ref, csvSHA256 string) ([]Roster, error)
}

// upstream connects the records with the selection they were exported from. What
// cannot be found or does not fit is a gap, never filled in.
func (s *Store) upstream(x *source, records keyset) (*Upstream, error) {
	const name = "measurement.json"
	i := slices.IndexFunc(x.Manifest.Files, func(f baseline.Source) bool {
		return f.Role == "input" && (f.Path == name || strings.HasSuffix(f.Path, "/"+name))
	})
	if i < 0 {
		return nil, nil
	}
	gap := func(why string) (*Upstream, error) { return &Upstream{State: "gap", Gap: why}, nil }
	raw, err := estmodel.File(x.VerifiedRun, "input", x.Manifest.Files[i].Path)
	if err != nil {
		return nil, err
	}
	var m struct {
		Study       refs.Study `json:"study"`
		Measurement refs.Ref   `json:"measurement"`
		CSV         string     `json:"csv_sha256"`
	}
	if _, err = contrast.DecodeUnique(raw, &m); err != nil {
		return gap("取数说明无法读取")
	}
	if m.Study != x.study {
		return nil, &Error{Code: "study_mismatch", Fields: []string{name}}
	}
	// Another input can have the same keys. The steps belong to the table that the
	// lineage took the records from.
	table, archived := strings.CutPrefix(x.data.Declaration().Levels[RecordLevel].File, "evidence/files/")
	if !archived || !slices.ContainsFunc(x.Manifest.Files, func(f baseline.Source) bool { return f.Role == "input" && f.Path == table && f.SHA256 == m.CSV }) {
		return gap("取数说明所指的表不是本次运行使用的记录表")
	}
	if s.Rosters == nil {
		return gap("没有可读取的逐步名单")
	}
	list, err := s.Rosters.Steps(x.study, m.Measurement, m.CSV)
	if err != nil || len(list) == 0 {
		return gap("逐步名单取不到")
	}
	out := &Upstream{State: "linked"}
	for i, r := range list {
		in, kept, named := newKeyset(r.In), newKeyset(r.Out), []string{}
		unexplained := !estmodel.Legible(r.ID) || !estmodel.Legible(r.Rule)
		for _, e := range r.Exited {
			named = append(named, e.Key)
			unexplained = unexplained || len(e.Reasons) == 0 || slices.ContainsFunc(e.Reasons, func(s string) bool { return !estmodel.Legible(s) })
		}
		if unexplained {
			return gap("逐步名单缺少规则或原因：" + r.ID)
		}
		if len(in.has) != len(r.In) || len(kept.has) != len(r.Out) || len(newKeyset(named).has) != len(named) {
			return gap("逐步名单有重复的键：" + r.ID)
		}
		if i > 0 && len(in.apart(newKeyset(list[i-1].Out))) > 0 || len(kept.minus(in)) > 0 || len(newKeyset(in.minus(kept)).apart(newKeyset(named))) > 0 {
			return gap("逐步名单前后不一致：" + r.ID)
		}
		out.Steps = append(out.Steps, Step{ID: r.ID, Rule: r.Rule, Level: RecordLevel, In: len(r.In), Out: len(r.Out), Exited: r.Exited, Added: []Exit{}})
	}
	if len(newKeyset(list[len(list)-1].Out).apart(records)) > 0 {
		return gap("逐步名单的结果与本次运行的记录不同")
	}
	return out, nil
}
