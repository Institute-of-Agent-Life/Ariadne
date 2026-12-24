package explain

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Ways to name what a lever changes. One is enough: the others follow.
const (
	CommandFlag = "command_flag" // a flag of the model or of the cleaning step
	ModelField  = "model_field"  // a setting that one flag of the model changes
	SampleRule  = "sample_rule"  // a lever that branches use, by its id
)

// LeverSpec is a lever as the researcher names it.
type LeverSpec struct {
	ID     string   `json:"id"`
	Target string   `json:"target"`
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

// Lever adds everywhere that a value shows. A run has to show the same value in
// all of these places.
type Lever struct {
	LeverSpec
	Flag     string   `json:"flag,omitempty"`     // in the command
	Settings []string `json:"settings,omitempty"` // that the value changes in the model
	Slot     *slot    `json:"slot,omitempty"`     // for one that branches use
}

// slot is how a lever of branches is written in a command, and in which one.
type slot struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Flag     string `json:"flag"`
	Position int    `json:"position"`
	Step     string `json:"step"`
	Stage    int    `json:"stage"`
}

func slotOf(in *branch.Levers, l branch.Lever) slot {
	return slot{l.ID, l.Kind, l.Flag, l.Position, in.Step, in.Stage}
}

// commands reads the levers that branches of this run use. A run may register
// none, but what it registers has to be readable, about this study, and without
// two meanings: a value stands for one argument, and a place for one lever.
func (x *source) commands() (*branch.Levers, error) {
	out := &branch.Levers{}
	if !slices.ContainsFunc(x.Manifest.Files, func(f baseline.Source) bool { return f.Role == "support" && f.Path == "levers.json" }) {
		return out, nil
	}
	bad := func(field ...string) error {
		return &Error{Code: "invalid_lever", Fields: append([]string{"levers.json"}, field...)}
	}
	raw, err := estmodel.File(x.VerifiedRun, "support", "levers.json")
	if err != nil {
		return nil, bad()
	}
	tree, err := contrast.DecodeUnique(raw, out)
	if fields, _ := tree.(map[string]any); err != nil || out.Schema != "ariadne.levers/v1" || out.Study != x.study.ID || fields["stage"] == nil || out.GapExit < 1 || out.GapExit > 255 || len(out.Levers) == 0 {
		return nil, bad()
	}
	argv := x.command(out)
	if argv == nil {
		return nil, bad("stage")
	}
	ids, places := map[string]bool{}, map[string]bool{}
	for _, l := range out.Levers {
		place := l.Flag
		if l.Kind == "enum" {
			place = fmt.Sprint(l.Position)
		}
		if !estmodel.Legible(l.ID) || strings.TrimSpace(l.Label) == "" && l.Kind != "model" || ids[l.ID] || places[place] || !coherent(l, argv) {
			return nil, bad(l.ID)
		}
		ids[l.ID], places[place] = true, true
	}
	return out, nil
}

// coherent says that a lever is in the command where it says, and that its values and
// their arguments give each other. Those of the model were checked with its declaration.
func coherent(l branch.Lever, argv []string) bool {
	given := map[string]bool{}
	for id, v := range l.Values {
		if !estmodel.Legible(id) || l.Kind == "enum" && (v.Argv.Word == "" || !complete(v.Rule) || given[v.Argv.Word]) {
			return false
		}
		given[v.Argv.Word] = true
	}
	_, known := l.Values[l.Default]
	switch l.Kind {
	case "enum":
		return l.Position > 0 && l.Position < len(argv)
	case "model":
		return true
	case "option", "set":
		// A script can take a shorter flag for the whole one.
		return strings.HasPrefix(l.Flag, "--") && !strings.ContainsAny(l.Flag, " =\x00") && (l.Kind == "set" || known) && !slices.ContainsFunc(argv, func(a string) bool {
			a, _, _ = strings.Cut(a, "=")
			return len(a) > 2 && a != l.Flag && strings.HasPrefix(l.Flag, a)
		})
	}
	return false
}

func complete(r *lineage.Rule) bool {
	return r != nil && !slices.Contains([]string{r.Label, r.Dedupe, r.Weights, r.Missing, r.Threshold, r.Restore}, "")
}

// command is the one that the levers of branches change, or nil.
func (x *source) command(l *branch.Levers) []string {
	i := slices.IndexFunc(x.Manifest.Steps, func(s baseline.Step) bool { return s.Name == l.Step })
	if i < 0 || l.Stage < 0 || l.Stage >= len(x.Manifest.Steps[i].Pipeline) {
		return nil
	}
	return x.Manifest.Steps[i].Pipeline[l.Stage]
}

// resolve finds each lever in the model declaration or among those of branches.
func (x *source) resolve(list []LeverSpec) ([]Lever, error) {
	commands, err := x.commands()
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, &Error{Code: "invalid_lever", Fields: []string{"levers"}}
	}
	out := []Lever{}
	for _, s := range list {
		bad := func(code string) error { return &Error{Code: code, Fields: []string{"levers." + s.ID, s.Name}} }
		l := Lever{LeverSpec: s}
		flags := x.model.Model.Declaration.Flags
		var matches []string
		switch s.Target {
		case CommandFlag:
			if flags[s.Name] != nil {
				matches = append(matches, s.Name)
			}
		case ModelField:
			for _, f := range slices.Sorted(maps.Keys(flags)) {
				if slices.Contains(patched(flags[f]), s.Name) {
					matches = append(matches, f)
				}
			}
		}
		var known []string
		if len(matches) == 1 {
			l.Flag, l.Settings = matches[0], patched(flags[matches[0]])
			known = slices.Sorted(maps.Keys(flags[l.Flag]))
		}
		for _, c := range commands.Levers {
			// The declaration of the model already has the flag of such a lever.
			if c.Kind == "model" {
				continue
			}
			if s.Target == SampleRule && c.ID == s.Name || s.Target == CommandFlag && c.Flag != "" && c.Flag == s.Name {
				if c.Kind == "set" {
					return nil, bad("unsupported_lever")
				}
				matches = append(matches, c.ID)
				at := slotOf(commands, c)
				l.Flag, l.Slot = c.Flag, &at
				known = slices.Sorted(maps.Keys(c.Values))
			}
		}
		if len(matches) != 1 {
			return nil, bad("unknown_lever")
		}
		if !estmodel.Legible(s.ID) || slices.ContainsFunc(out, func(o Lever) bool { return o.ID == s.ID || reflect.DeepEqual(o.Slot, l.Slot) && o.Flag == l.Flag }) {
			return nil, bad("invalid_lever")
		}
		if len(s.Values) == 0 || len(slices.Compact(slices.Sorted(slices.Values(s.Values)))) != len(s.Values) ||
			slices.ContainsFunc(s.Values, func(v string) bool { return !slices.Contains(known, v) }) {
			return nil, bad("invalid_lever")
		}
		out = append(out, l)
	}
	return out, nil
}

// patched lists the settings that any value of a flag changes.
func patched(values map[string]estmodel.Patch) []string {
	seen := map[string]bool{}
	for _, p := range values {
		for k := range p {
			seen[k] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func text(v any) string { b, _ := refs.Canonical(v); return string(b) }

// observe reads the value of every lever from the command, removes what follows
// from it, and keeps all the rest of the run for comparison.
func (x *source) observe(levers []Lever) observation {
	o := observation{run: x.run, profile: profile{}}
	commands, err := x.commands()
	if err != nil {
		o.off = []string{"levers.json"}
		return o
	}
	m := x.model.Model
	for _, f := range x.Manifest.Files {
		// The lineage names the branch, so it is compared by its parts below. There
		// is one, among the support files.
		if f.Role != "support" || !strings.HasSuffix(f.Path, ".lineage.json") {
			o.profile["files."+f.Role+"."+f.Path] = f.SHA256
		}
	}
	var settings map[string]any
	_ = json.Unmarshal([]byte(text(m.Expected)), &settings)
	sample := x.sampleRule()
	argv, flags := map[[2]int][]string{}, map[[2]int][]string{}
	for i, s := range x.Manifest.Steps {
		for j, a := range s.Pipeline {
			argv[[2]int{i, j}] = slices.Clone(a)
		}
	}
	values := map[string]string{} // by the id that branches use
	for _, l := range levers {
		for _, k := range l.Settings {
			delete(settings, k)
		}
		if l.Slot == nil {
			at := [2]int{m.Declaration.Stage.Step, m.Declaration.Stage.Stage}
			o.at = append(o.at, m.Flags[l.Flag])
			flags[at] = append(flags[at], l.Flag)
			for _, c := range commands.Levers {
				if c.Kind == "model" && c.Flag == l.Flag {
					values[c.ID] = chosen(c, x.command(commands))
				}
			}
			continue
		}
		// Only the same place in the same command can be left out of what is compared.
		i := slices.IndexFunc(commands.Levers, func(c branch.Lever) bool { return slotOf(commands, c) == *l.Slot })
		if i < 0 {
			o.off = append(o.off, "levers."+l.ID)
			o.at = append(o.at, "")
			continue
		}
		step := slices.IndexFunc(x.Manifest.Steps, func(s baseline.Step) bool { return s.Name == commands.Step })
		at := [2]int{step, commands.Stage}
		value := sample.take(commands.Levers[i], x.command(commands))
		values[l.Slot.ID] = value
		o.at = append(o.at, value)
		if l.Slot.Kind == "enum" {
			argv[at][l.Slot.Position] = "<" + l.Slot.ID + ">"
		} else {
			flags[at] = append(flags[at], l.Flag)
		}
	}
	// The flags go last, since the positions count them.
	for at, list := range flags {
		for _, f := range list {
			argv[at] = withoutFlag(argv[at], f)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(settings)) {
		o.profile["settings."+k] = text(settings[k])
	}
	for i, s := range x.Manifest.Steps {
		for j := range s.Pipeline {
			o.profile[fmt.Sprintf("command.%s.%d", s.Name, j)] = text(argv[[2]int{i, j}])
		}
		o.profile["command."+s.Name] = text([]string{s.Role, s.Workdir})
	}
	for k, v := range sample.fields() {
		o.profile["sample."+k] = v
	}
	o.off = append(o.off, sample.off...)
	used := []string{m.Expected.Engine}
	if slices.ContainsFunc(levers, func(l Lever) bool { return slices.Contains(l.Settings, "engine") }) {
		used = slices.Sorted(maps.Keys(m.Declaration.Engines))
	}
	for _, name := range used {
		if o.profile["engine."+name] = x.engine(name); o.profile["engine."+name] == "" {
			o.off = append(o.off, "engine."+name)
		}
	}
	// What the manifest says in words is all there is about some samples.
	o.profile["spec.sample"] = x.Manifest.Spec.Sample
	o.profile["period"] = text(x.audit.Period)
	o.profile["term"] = x.Manifest.Target.Term
	o.off = append(o.off, x.changes(commands, values)...)
	x.estimate(&o)
	return o
}

// engine is what the probe of an engine printed, with its version.
func (x *source) engine(name string) string {
	name = x.model.Model.Declaration.Engines[name].Probe
	for _, p := range x.Record.EnvProbes {
		if b, err := x.Evidence(p.Stdout); p.Name == name && err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func withoutFlag(argv []string, flag string) []string {
	out := []string{}
	for i := 0; i < len(argv); i++ {
		if argv[i] == flag {
			i++
		} else if !strings.HasPrefix(argv[i], flag+"=") {
			out = append(out, argv[i])
		}
	}
	return out
}

// sampleRule is how a run made its sample, as the lineage has it.
type sampleRule struct {
	declaration *lineage.Declaration
	used        map[string]bool // rules in the member table
	levels      map[string]lineage.Level
	replaced    string // the rule that a lever chose
	off         []string
}

func (x *source) sampleRule() *sampleRule {
	r := &sampleRule{declaration: x.data.Declaration(), used: map[string]bool{}, levels: map[string]lineage.Level{}}
	entries, err := x.data.Entries()
	if err != nil {
		r.off = append(r.off, "sample.members")
	}
	for _, e := range entries {
		r.used[e.Rule] = true
	}
	// A run whose members are not what their rule gives is no example of the rule.
	for _, c := range x.data.MemberConflicts() {
		if field := "sample." + c.Check; !slices.Contains(r.off, field) {
			r.off = append(r.off, field)
		}
	}
	for k, l := range r.declaration.Levels {
		l.Columns = maps.Clone(l.Columns)
		r.levels[k] = l
	}
	return r
}

// chosen is the value that a command gives a lever. A set has all of its entries.
func chosen(c branch.Lever, argv []string) string {
	given := []string{}
	for i, a := range argv {
		if c.Kind == "enum" {
			break
		}
		if a == c.Flag && i+1 < len(argv) {
			given = append(given, argv[i+1])
		} else if v, ok := strings.CutPrefix(a, c.Flag+"="); ok {
			given = append(given, v)
		}
	}
	switch {
	case c.Kind == "model":
		value, _, _ := c.Setting(argv)
		return value
	case c.Kind == "set":
		slices.Sort(given)
		return text(given)
	case c.Kind == "option" && len(given) > 0:
		return given[len(given)-1]
	case c.Kind == "option":
		return c.Default
	}
	for _, id := range slices.Sorted(maps.Keys(c.Values)) {
		if c.Position < len(argv) && c.Values[id].Argv.Word == argv[c.Position] {
			return id
		}
	}
	return ""
}

// take reads the value of a lever from the command and removes it from the rule.
// What the lineage shows for another value than the command is recorded.
func (r *sampleRule) take(c branch.Lever, argv []string) string {
	value := chosen(c, argv)
	if c.Kind == "enum" {
		v := c.Values[value]
		if value == "" || v.Rule == nil || !r.used[v.Argv.Word] || r.declaration.Rules[v.Argv.Word] != *v.Rule {
			r.off = append(r.off, "sample.rules")
			return value
		}
		r.replaced = v.Argv.Word
		return value
	}
	columns := r.levels["membership"].Columns
	shown := map[string]string{}
	for _, v := range c.Values {
		for k := range v.MembershipColumns {
			if columns[k] != "" {
				shown[k] = columns[k]
			}
		}
	}
	if !maps.Equal(shown, c.Values[value].MembershipColumns) {
		r.off = append(r.off, "sample.levels")
	}
	maps.DeleteFunc(columns, func(k, _ string) bool { _, ok := shown[k]; return ok })
	return value
}

func (r *sampleRule) fields() map[string]string {
	rules, exceptions := map[string]lineage.Rule{}, []lineage.Exception{}
	name := func(rule string) string {
		if rule == r.replaced && rule != "" {
			return "<lever>"
		}
		return rule
	}
	for k := range r.used {
		if name(k) == k {
			rules[k] = r.declaration.Rules[k]
		}
	}
	for _, e := range r.declaration.Exceptions {
		e.Rule, e.Note = name(e.Rule), ""
		exceptions = append(exceptions, e)
	}
	slices.SortFunc(exceptions, func(a, b lineage.Exception) int { return strings.Compare(a.Key, b.Key) })
	return map[string]string{"rules": text(rules), "levels": text(r.levels), "exceptions": text(exceptions)}
}

// changes compares the record of a derived run with its command and that of the
// run that it was derived from.
func (x *source) changes(commands *branch.Levers, values map[string]string) []string {
	d := x.Manifest.Derivation
	if d == nil {
		return nil
	}
	base, err := x.store.open(x.study, d.BaseRun)
	if err != nil {
		return []string{"derivation.base_run"}
	}
	defer base.Close()
	before, after := base.command(commands), x.command(commands)
	if base.RunSHA256() != d.BaseRunSHA256 || before == nil || after == nil {
		return []string{"derivation.base_run"}
	}
	return unrecorded(d, commands.Levers, before, after, values)
}

// unrecorded lists where a record does not say exactly what differs between two
// commands, and what differs but is not among the declared levers.
func unrecorded(d *baseline.Derivation, levers []branch.Lever, before, after []string, declared map[string]string) []string {
	out := []string{}
	if d.CodeChange != nil {
		out = append(out, "derivation.code_change")
	}
	actual := map[string][2]string{}
	for _, l := range levers {
		if a, b := chosen(l, before), chosen(l, after); a != b {
			actual[l.ID] = [2]string{a, b}
		}
	}
	for _, c := range d.Changes {
		want, ok := actual[c.Lever]
		if _, known := declared[c.Lever]; !ok || !known || want != [2]string{c.Old, c.New} || len(c.Add)+len(c.Remove) > 0 {
			out = append(out, "derivation.changes."+c.Lever)
		}
		delete(actual, c.Lever)
	}
	for _, id := range slices.Sorted(maps.Keys(actual)) {
		out = append(out, "derivation.changes."+id)
	}
	return out
}

// estimate takes the recalculated number of a run, which its report can have
// rounded. A model that cannot be recalculated keeps the reported one, on which
// all accounts agree, if that has a sign.
func (x *source) estimate(o *observation) {
	f, err := x.frame()
	if err != nil {
		o.reason = err.Error()
		return
	}
	if f.NoEstimate != nil {
		o.reason = f.NoEstimate.Cause
		return
	}
	v, err := f.Verify()
	switch {
	case err != nil:
		o.reason = err.Error()
		return
	case v.State == NotReproduced:
		o.reason = NotReproduced
		return
	}
	inf := f.report.Inference
	b, first := rational(inf.Estimate.String())
	se, second := rational(inf.SE.String())
	if !first || !second {
		o.reason = "invalid_number"
		return
	}
	printed, _ := rational(f.extracted[0])
	var signed bool
	if v.usable() {
		// Zero is a result only when the report and the extracted value say so too.
		none := b.Sign() == 0 && printed.Sign() == 0 && *v.Estimate == 0
		signed = none || !v.negligible()
		b, se = new(big.Rat).SetFloat64(*v.Estimate), new(big.Rat).SetFloat64(*v.SE)
	} else {
		signed = printed.Sign() != 0 && math.Abs(float(b)) > small*float(se)
	}
	if !signed {
		o.reason = "sign_undetermined"
		return
	}
	o.estimate, o.se = b, se
}
