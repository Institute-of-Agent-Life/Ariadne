package branch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"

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
	field, options, settings := studydecl.Field(l.Flag), d.Flags[l.Flag], map[string]any{}
	of := func(s studydecl.Settings) any { return tree(encode(s)).(map[string]any)[field] }
	for _, v := range l.Values {
		word := v.Argv.Word
		patch := options[word]
		var s studydecl.Settings
		if !v.Argv.List || !valid(word) || len(patch) != 1 || patch[field] == nil || json.Unmarshal(encode(patch), &s) != nil || of(s) == nil ||
			v.Rule != nil || v.File != "" || len(v.MembershipColumns) > 0 {
			return bad("取值与 model.json 不符")
		}
		settings[word] = of(s)
	}
	if len(l.Values) != len(options) || len(settings) != len(options) {
		return bad("取值与 model.json 不符")
	}
	if v, ok := l.Values[l.Default]; !ok || !reflect.DeepEqual(settings[v.Argv.Word], of(d.Base)) {
		return bad("默认值不是 model.json 的基础设定")
	}
	return nil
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

// parseModel reads a lever of a model. Its place in the command cannot be the one
// that another lever counts to.
func (b *baseData) parseModel(x Lever, argv []string, positions map[int]bool) error {
	d, e := modelDecl(b.files["model.json"])
	if e != nil {
		return e
	}
	if d.Stage != (studydecl.Stage{Step: 0, Stage: b.commands.Stage}) {
		return fmt.Errorf("%w: 模型不在 levers.json 所指的阶段，预览看不到它的改动", ErrInvalid)
	}
	if e = x.Declares(d); e != nil {
		return e
	}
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
		if c.New == c.Old {
			return fmt.Errorf("%w: %q 没有改变", ErrScope, c.Lever)
		}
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

// resampled reports whether a unit differs only in whether it is in the sample.
func (b *baseData) resampled(old, next row) bool {
	next = maps.Clone(next)
	if in := b.col("unit", "in_sample"); next != nil {
		next[in] = old[in]
	}
	return reflect.DeepEqual(old, next)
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

// relabeled changes the branch and the labels of the cleaning in the bytes of a
// declaration. Two models are only comparable if every other byte is the same.
func relabeled(raw []byte, decl lineage.Declaration) []byte {
	with := map[string]any{".branch": decl.Branch}
	for i, n := range decl.Flow.Nodes {
		if n.Kind == "cleaning" {
			with[fmt.Sprintf(".flow.nodes[%d].label", i)] = n.Label
		}
	}
	return splice(raw, "", with)
}

// splice puts values in their places in raw, which is valid JSON.
func splice(raw []byte, at string, with map[string]any) []byte {
	if v, ok := with[at]; ok {
		return encode(v)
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
