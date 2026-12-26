package branch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

// scopeModel turns one or more levers of the model and nothing of the cleaning.
// The kind of those levers has the same name.
const scopeModel = "model"

// taken are names that mean something else in the changes of a proposal.
var taken = []string{"dedupe", "definition", "restore", "restore_record", "exclude_product", scopeInputs}

// Declares checks that a lever of a model has the values that model.json declares
// for its flag, one to one, and that a command without the flag has the default.
func (l Lever) Declares(d studydecl.ModelDecl) error {
	bad := func(what string) error {
		return fmt.Errorf("%w: 模型杠杆 %q 的%s", ErrInvalid, l.ID, what)
	}
	if !valid(l.ID) || slices.Contains(taken, l.ID) || l.Position != 0 || l.Domain+l.Rule != "" {
		return bad("名称或格式不符")
	}
	options, words := d.Flags[l.Flag], map[string]bool{}
	for id, v := range l.Values {
		if _, ok := l.sets(d, id); !ok || !valid(id) || !v.Argv.List || !valid(v.Argv.Word) || v.Rule != nil || v.File != "" || len(v.MembershipColumns) > 0 {
			return bad("取值与 model.json 不符")
		}
		words[v.Argv.Word] = true
	}
	if len(l.Values) != len(options) || len(words) != len(options) {
		return bad("取值与 model.json 不符")
	}
	if s, ok := l.sets(d, l.Default); !ok || !reflect.DeepEqual(s, d.Base) {
		return bad("默认值不是 model.json 的基础设定")
	}
	return nil
}

// sets returns the settings of a command that gives the lever this value and nothing else.
func (l Lever) sets(d studydecl.ModelDecl, value string) (studydecl.Settings, bool) {
	s := d.Base
	ok := studydecl.Field(l.Flag) != "joint" && d.Apply(&s, l.Flag, l.Values[value].Argv.Word) == ""
	return s, ok
}

// Setting finds the value that a command gives to a lever of a model, and the
// place of its flag. Without the flag it is the default, at -1.
func (l Lever) Setting(argv []string) (value string, at int, err error) {
	value, at = l.Default, -1
	for i := 1; i < len(argv); i++ {
		flag, word, width := flagValue(argv, i)
		if flag != l.Flag {
			continue
		}
		ids := slices.DeleteFunc(sorted(l.Values), func(id string) bool { return l.Values[id].Argv.Word != word })
		if at >= 0 || len(ids) != 1 {
			return "", -1, fmt.Errorf("%w: 模型旗标 %s 重复，或取值没有声明", ErrInvalid, l.Flag)
		}
		value, at = ids[0], i
		i += width - 1
	}
	return value, at, nil
}

// Turn gives a lever of a model another value in a command that Setting can read.
func (l Lever) Turn(argv []string, value string) []string {
	argv = slices.Clone(argv)
	word := l.Values[value].Argv.Word
	if _, at, _ := l.Setting(argv); at < 0 {
		return append(argv, l.Flag, word)
	} else if strings.Contains(argv[at], "=") {
		argv[at] = l.Flag + "=" + word
	} else {
		argv[at+1] = word
	}
	return argv
}

// readModel reads the declaration that the levers of a model are held to, as the check
// of the numbers does.
func (b *baseData) readModel() (e error) {
	if !slices.ContainsFunc(b.manifest.Files, func(f baseline.Source) bool { return f.Role == "support" && f.Path == "model.json" }) {
		return fmt.Errorf("%w: model.json 没有登记为 support", ErrInvalid)
	}
	if b.model, e = modelDecl(b.files["model.json"]); e != nil {
		return e
	}
	if b.model.Stage != (studydecl.Stage{Step: 0, Stage: b.commands.Stage}) {
		return fmt.Errorf("%w: 模型不在 levers.json 所指的阶段，预览看不到它的改动", ErrInvalid)
	}
	if _, issues := b.commands.declared(b.model); len(issues) > 0 {
		return fmt.Errorf("%w: 模型杠杆与 model.json 或预览命令不符：%s", ErrInvalid, strings.Join(issues, "、"))
	}
	return nil
}

// parseModel finds the value of a lever of a model. Its place in the command cannot be
// the one that another lever counts to.
func (b *baseData) parseModel(x Lever, argv []string, positions map[int]bool) error {
	value, at, e := x.Setting(argv)
	if e != nil {
		return e
	}
	if at >= 0 {
		_, _, width := flagValue(argv, at)
		if at += width - 1; positions[at] {
			return ErrInvalid
		}
		positions[at] = true
	}
	b.values[x.ID] = value
	return nil
}

// admitsModel checks the changes of a proposal, which are in the order of their levers.
func (b *baseData) admitsModel(changes []Change) error {
	if len(changes) == 0 {
		return ErrScope
	}
	for i, c := range changes {
		l := b.levers[c.Lever]
		if l.Kind != scopeModel || i > 0 && changes[i-1].Lever >= c.Lever || len(c.Base)+len(c.Add)+len(c.Remove) != 0 {
			return fmt.Errorf("%w: 模型方案只能改模型杠杆，每个一次：%q", ErrScope, c.Lever)
		}
		if _, ok := l.Values[c.New]; !ok || c.Old != b.values[c.Lever] {
			return fmt.Errorf("%w: %q 的原值与基准不符，或新值没有声明", ErrScope, c.Lever)
		}
		old, _ := l.sets(b.model, c.Old)
		if next, _ := l.sets(b.model, c.New); reflect.DeepEqual(old, next) {
			return fmt.Errorf("%w: %q 的取值 %s 与 %s 是同一设定，模型没有改变", ErrScope, c.Lever, c.Old, c.New)
		}
	}
	return nil
}

// admitsCommand refuses a change whose run could not be compared, because the check of
// its numbers does not accept its command. Both read it with the same function.
func (b *baseData) admitsCommand(p *Proposal) error {
	steps := slices.Clone(b.manifest.Steps)
	steps[0].Pipeline = slices.Clone(steps[0].Pipeline)
	steps[0].Pipeline[b.commands.Stage] = b.arguments(p)
	x := baseline.Derivation{Mode: "run", Changes: p.Changes}
	if b.history != nil {
		x.Changes = earlier(p.Changes, b.history.Changes)
	}
	if _, issues := b.commands.Command(b.model, steps, &x); len(issues) > 0 {
		return fmt.Errorf("%w: 这个基准的命令不能用来比较模型：%s", ErrInvalid, strings.Join(issues, "、"))
	}
	return nil
}

// resamples reports whether another sample can follow from a change of the model.
// A term can lack a value where the others have one.
func (p *Proposal) resamples(b *baseData) bool {
	return slices.ContainsFunc(p.Changes, func(c Change) bool {
		return slices.Contains([]string{"terms", "sample", "products"}, studydecl.Field(b.levers[c.Lever].Flag))
	})
}

// kept reports whether a unit is in t as it is in the base. Only the mark of one that
// entered or left the sample can differ.
func (b *baseData) kept(t tables, unit string) bool {
	old, next, mark := b.data["unit"][unit], t["unit"][unit], b.col("unit", "in_sample")
	if old != nil && (b.data["sample"][unit] != nil) != (t["sample"][unit] != nil) && slices.Contains([]string{"1", "0", ""}, next[mark]) {
		old = maps.Clone(old)
		old[mark] = next[mark]
	}
	return reflect.DeepEqual(old, next)
}

// misplaced are the units about which the sample of t and the marks of its units do not
// agree. A base can have the same fault as what is compared with it.
func (b *baseData) misplaced(t tables) (out []string) {
	for _, k := range union(t["unit"], t["sample"]) {
		if (t["sample"][k] != nil) != (b.get(t, "unit", k, "in_sample") == "1") {
			out = append(out, k)
		}
	}
	return out
}

// reachedByModel starts at the estimate, and at the sample if that can change or,
// once there is a preview, if it did.
func (b *baseData) reachedByModel(p *Proposal, v *Preview) []Reached {
	sample := p.resamples(b)
	if v != nil && v.Status == "succeeded" {
		sample = len(v.Sample.Added)+len(v.Sample.Removed) > 0
	}
	return b.downstream(func(n lineage.FlowNode) bool { return n.Kind == "estimate" || sample && n.Kind == "sample" })
}

// relabeled changes the branch in the bytes of a declaration and ends the labels of the
// cleaning with note. Two models are only comparable if every other byte is the same.
func relabeled(raw []byte, decl lineage.Declaration, note string) []byte {
	with := map[string]func([]byte) []byte{".branch": func([]byte) []byte { return encode(decl.Branch) }}
	for i, n := range decl.Flow.Nodes {
		if n.Kind == "cleaning" {
			with[fmt.Sprintf(".flow.nodes[%d].label", i)] = func(label []byte) []byte {
				return append(bytes.Clone(label[:len(label)-1]), encode(note)[1:]...)
			}
		}
	}
	return splice(raw, "", with)
}

// splice changes the values in their places in raw, which is valid JSON.
func splice(raw []byte, at string, with map[string]func([]byte) []byte) []byte {
	if change, ok := with[at]; ok {
		return change(raw)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	open, _ := dec.Token()
	if open != json.Delim('{') && open != json.Delim('[') {
		return raw
	}
	var out []byte
	last := 0
	for i := 0; dec.More(); i++ {
		name := fmt.Sprintf("%s[%d]", at, i)
		if open == json.Delim('{') {
			key, _ := dec.Token()
			name = at + "." + key.(string)
		}
		var v json.RawMessage
		if e := dec.Decode(&v); e != nil {
			panic(e)
		}
		end := int(dec.InputOffset())
		out = append(append(out, raw[last:end-len(v)]...), splice(v, name, with)...)
		last = end
	}
	return append(out, raw[last:]...)
}

// splitFlag consumes one argument or one complete long option. The
// model and cleaning stages use identical tokenization.
func splitFlag(argv []string) (name, value string, width int) {
	if !strings.HasPrefix(argv[0], "--") {
		return "", "", 1
	}
	name, value, joined := strings.Cut(argv[0], "=")
	if joined || len(argv) < 2 || strings.HasPrefix(argv[1], "--") {
		return name, value, 1
	}
	return name, argv[1], 2
}

// Inherited returns the derivation of a run together with what its bases changed
// before it. A run keeps their cleaning flags, and the nearest change of a lever
// decides. What the archive cannot tell about a base explains no flag.
func Inherited(v *baseline.VerifiedRun) *baseline.Derivation {
	x := v.Record.Derivation
	if x == nil {
		return nil
	}
	all := *x
	all.Changes = slices.Clone(x.Changes)
	for {
		base, err := v.Origin(x)
		if err != nil || base == nil || base.Mode != "run" {
			return &all
		}
		all.Changes = earlier(all.Changes, base.Changes)
		x = base
	}
}

// earlier adds the changes of a base for the levers that were left alone since.
func earlier(now, base []Change) []Change {
	turned := func(c Change) bool {
		return slices.ContainsFunc(now, func(n Change) bool { return n.Lever == c.Lever })
	}
	return append(slices.Clone(now), slices.DeleteFunc(slices.Clone(base), turned)...)
}

// changeOf finds what a derivation says about a lever. Two changes say nothing.
func changeOf(lever Lever, x *baseline.Derivation) (change *baseline.LeverChange, ok bool) {
	if x != nil && x.Mode == "run" {
		for i := range x.Changes {
			if x.Changes[i].Lever == lever.ID {
				if change != nil {
					return nil, false
				}
				change = &x.Changes[i]
			}
		}
	}
	return change, true
}

func checkCleaning(lever Lever, values []string, x *baseline.Derivation) bool {
	change, ok := changeOf(lever, x)
	if !ok || change == nil {
		return ok && len(values) == 0
	}
	switch lever.Kind {
	case "option":
		if change.New == lever.Default {
			return len(values) == 0
		}
		return len(values) == 1 && values[0] == change.New
	case "set":
		want := slices.Clone(change.Add)
		for _, key := range change.Base {
			if !slices.Contains(change.Remove, key) {
				want = append(want, key)
			}
		}
		slices.Sort(values)
		slices.Sort(want)
		return len(slices.Compact(slices.Clone(values))) == len(values) && slices.Equal(values, want)
	}
	return false
}

// Command is what the steps of a run say about the levers and the model of a study.
type Command struct {
	Settings studydecl.Settings
	Flags    map[string]string // of the model, and of the cleaning as lists
	Fixed    []string          // what else the stage of the model is given
}

// Command reads the steps of a run and how it was derived, if it was. Each issue is a
// place that has no single meaning. A run with one is never compared.
func (l Levers) Command(d studydecl.ModelDecl, steps []baseline.Step, x *baseline.Derivation) (c Command, issues []string) {
	c.Settings = d.Base
	if !d.ValidWeight(d.Base.Weights) {
		issues = append(issues, "base.weights")
	}
	clean, models := map[string]Lever{}, map[string]Lever{}
	for _, lever := range l.Levers {
		if lever.Kind == scopeModel {
			models[lever.Flag] = lever
		} else if _, exists := d.Flags[lever.Flag]; !exists && lever.Flag != "" {
			clean[lever.Flag] = lever
		}
	}
	c.Flags = map[string]string{}
	// A run that already carries a flag of the preview, in full or abbreviated, is not a
	// comparable formal run.
	flags, wrong := l.declared(d)
	issues = append(issues, wrong...)
	var cleanStage bool
	for i, step := range steps {
		for j, argv := range step.Pipeline {
			modelHere := d.Stage == (studydecl.Stage{Step: i, Stage: j})
			cleanHere := step.Name == l.Step && j == l.Stage
			cleanStage = cleanStage || cleanHere
			prefix := fmt.Sprintf("steps[%d].pipeline[%d].argv.", i, j)
			values := map[string][]string{}
			for len(argv) > 0 {
				f, v, width := splitFlag(argv)
				arg := argv[0]
				argv = argv[width:]
				if f == "" {
					if modelHere {
						c.Fixed = append(c.Fixed, arg)
					}
					continue
				}
				if _, ok := clean[f]; ok {
					if !cleanHere || v == "" {
						issues = append(issues, prefix+f)
					} else {
						values[f] = append(values[f], v)
					}
					continue
				}
				if !modelHere {
					// Other stages may have their own options.
					if short(f, flags) != "" {
						issues = append(issues, prefix+f)
					}
					continue
				}
				if _, found := c.Flags[f]; found || d.Flags[f][v] == nil {
					issues = append(issues, prefix+f)
					continue
				}
				d.Apply(&c.Settings, f, v)
				c.Flags[f] = v
			}
			if modelHere {
				for _, f := range sorted(models) {
					m := models[f]
					// A command that leaves the flag out has the default.
					if _, given := c.Flags[f]; !given {
						c.Flags[f] = m.Values[m.Default].Argv.Word
					}
					if change, ok := changeOf(m, x); !ok || change != nil && m.Values[change.New].Argv.Word != c.Flags[f] {
						issues = append(issues, prefix+f)
					}
				}
			}
			if cleanHere {
				for _, f := range sorted(clean) {
					if !checkCleaning(clean[f], values[f], x) {
						issues = append(issues, prefix+f)
					}
					if len(values[f]) > 0 {
						c.Flags[f] = string(encode(values[f]))
					}
				}
			}
		}
	}
	if len(clean)+len(models) > 0 && !cleanStage {
		issues = append(issues, "levers.stage")
	}
	s := c.Settings
	if len(issues) == 0 && (s.Outcome == "" || len(s.Terms) == 0 || s.Sample == "" || s.Inference.SEType == "" || s.Engine == "" || s.Products == "") {
		issues = append(issues, "expected")
	}
	if len(issues) == 0 {
		issues = d.Confused()
	}
	if at := d.Fault(); at != "" {
		return c, []string{at}
	}
	return c, issues
}

// turnsModel tells whether there are levers of the model.
func (l Levers) turnsModel() bool {
	return slices.ContainsFunc(l.Levers, func(x Lever) bool { return x.Kind == scopeModel })
}

// whole tells whether this is the name of a flag and nothing else.
func whole(flag string) bool {
	return strings.HasPrefix(flag, "--") && !strings.ContainsAny(flag, " =\x00")
}

// short finds the flag that a name in a command stands for, whole or cut off. A script can
// accept a cut off flag for the whole one.
func short(name string, flags []string) string {
	for _, flag := range flags {
		if strings.HasPrefix(name, "--") && strings.HasPrefix(flag, name) {
			return flag
		}
	}
	return ""
}

// declared returns the flags that model.json and levers.json know, and what is wrong with
// the levers whatever the command says.
func (l Levers) declared(d studydecl.ModelDecl) (flags, issues []string) {
	flags = sorted(d.Flags)
	turns, models := l.turnsModel(), map[string]bool{}
	// With levers of the model, a script must not be able to take one flag for another.
	clash := func(flag string, flags []string) bool {
		return slices.Contains(flags, flag) || turns && (!whole(flag) || short(flag, flags) != "")
	}
	for i, lever := range l.Levers {
		// Only a lever of the model is held to more than before there were any.
		twice := func(o Lever) bool {
			return (o.Kind == scopeModel || lever.Kind == scopeModel) && (o.ID == lever.ID || o.Flag == lever.Flag)
		}
		if slices.ContainsFunc(l.Levers[:i], twice) {
			issues = append(issues, "levers."+lever.ID)
		}
		if lever.Kind == scopeModel {
			if lever.Declares(d) != nil {
				issues = append(issues, "levers."+lever.ID)
			}
			models[lever.Flag] = true
		} else if lever.Flag != "" && clash(lever.Flag, sorted(d.Flags)) {
			issues = append(issues, "levers."+lever.ID+".flag")
		} else if lever.Flag != "" {
			flags = append(flags, lever.Flag)
		}
	}
	for _, flag := range sorted(d.Flags) {
		// A flag that alone has no lever could change the model without a trace.
		if turns && !models[flag] && studydecl.Field(flag) != "joint" {
			issues = append(issues, "levers."+flag)
		}
	}
	// Previews and batch checks add these flags themselves.
	if l.Batch != nil {
		if clash(l.Batch.Flag, flags) {
			issues = append(issues, "levers.batch.flag")
		}
		flags = append(flags, l.Batch.Flag)
	}
	if l.Preview != nil {
		var added []string
		for _, arg := range l.Preview.Append {
			flag, _, _ := strings.Cut(arg, "=")
			if !strings.HasPrefix(flag, "--") {
				continue
			}
			if clash(flag, flags) {
				issues = append(issues, "levers.preview.append."+flag)
			}
			added = append(added, flag)
		}
		flags = append(flags, added...)
	}
	return flags, issues
}
