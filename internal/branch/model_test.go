package branch

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

// turned gives another content to the declarations of a base, or another command.
func turned(t *testing.T, b *baseData, levers, model func(map[string]any), argv ...string) (*baseData, error) {
	t.Helper()
	x := *b
	x.commands, x.levers, x.values, x.sets = Levers{}, map[string]Lever{}, map[string]string{}, map[string][]string{}
	x.files = maps.Clone(b.files)
	for name, edit := range map[string]func(map[string]any){"levers.json": levers, "model.json": model} {
		if edit == nil {
			continue
		}
		var v map[string]any
		must(t, json.Unmarshal(b.files[name], &v))
		edit(v)
		x.files[name] = encode(v)
	}
	if argv != nil {
		x.manifest = baseline.Manifest{} // the copy shares its lists with b
		must(t, json.Unmarshal(encode(b.manifest), &x.manifest))
		x.manifest.Steps[0].Pipeline[0] = append([]string{"/usr/bin/python3", "scripts/pipeline.py"}, argv...)
	}
	return &x, x.parseLevers()
}

// lever edits one of the declared levers.
func lever(id string, edit func(map[string]any)) func(map[string]any) {
	return func(v map[string]any) {
		for _, x := range v["levers"].([]any) {
			if x := x.(map[string]any); x["id"] == id {
				edit(x)
			}
		}
	}
}

func value(id, name string, edit func(map[string]any)) func(map[string]any) {
	return lever(id, func(x map[string]any) { edit(x["values"].(map[string]any)[name].(map[string]any)) })
}

func TestModelLevers(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	want := map[string]string{"spec": "old", "sample": "original", "vcov": "cluster_app", "engine": "r", "products": "original"}
	if !maps.Equal(b.values, want) {
		t.Fatal(b.values)
	}
	set := func(k string, v any) func(map[string]any) { return func(x map[string]any) { x[k] = v } }
	patch := func(flag, name string, edit func(map[string]any)) func(map[string]any) {
		return func(m map[string]any) {
			edit(m["flags"].(map[string]any)[flag].(map[string]any)[name].(map[string]any))
		}
	}
	for name, c := range map[string]struct{ levers, model func(map[string]any) }{
		"value left out":     {levers: lever("vcov", func(x map[string]any) { delete(x["values"].(map[string]any), "hc1") })},
		"value not declared": {levers: value("spec", "new", set("argv", []string{"other"}))},
		"one word twice":     {levers: value("vcov", "iid", set("argv", []string{"hc1"}))},
		"two values, one word": {levers: lever("vcov", func(x map[string]any) {
			x["values"].(map[string]any)["again"] = map[string]any{"argv": []string{"hc1"}}
		})},
		"word like a flag": {levers: value("spec", "new", set("argv", []string{"--new"})), model: func(m map[string]any) {
			x := m["flags"].(map[string]any)["--spec"].(map[string]any)
			x["--new"] = x["new"]
			delete(x, "new")
		}},
		"word not in a list":    {levers: value("spec", "new", set("argv", "new"))},
		"two words":             {levers: value("spec", "new", set("argv", []string{"new", "new"}))},
		"no word":               {levers: value("spec", "new", set("argv", []string{}))},
		"null":                  {levers: value("spec", "new", set("argv", nil))},
		"rule":                  {levers: value("spec", "new", set("rule", map[string]any{"label": "x"}))},
		"file":                  {levers: value("spec", "new", set("file", "data/panel.csv"))},
		"column":                {levers: value("spec", "new", set("membership_columns", map[string]string{"label_state": "x"}))},
		"no default":            {levers: lever("spec", func(x map[string]any) { delete(x, "default") })},
		"other default":         {levers: lever("spec", set("default", "new"))},
		"unknown default":       {levers: lever("spec", set("default", "none"))},
		"position":              {levers: lever("spec", set("position", 3))},
		"domain":                {levers: lever("spec", set("domain", "unit"))},
		"lever rule":            {levers: lever("spec", set("rule", "text"))},
		"name of the cleaning":  {levers: lever("spec", set("id", "definition"))},
		"name of the inputs":    {levers: lever("spec", set("id", "inputs"))},
		"unsafe name":           {levers: lever("spec", set("id", "--spec"))},
		"flag not declared":     {levers: lever("spec", set("flag", "--other"))},
		"no flag":               {levers: lever("spec", func(x map[string]any) { delete(x, "flag") })},
		"flag of another":       {levers: lever("spec", set("flag", "--sample"))},
		"flag of the cleaning":  {levers: lever("restore_record", set("flag", "--spec"))},
		"flag of the preview":   {levers: func(v map[string]any) { v["preview"].(map[string]any)["append"] = []string{"--spec"} }},
		"flag of the batch":     {levers: set("batch", map[string]any{"flag": "--spec", "file": "data/panel.csv", "units": []string{"z99-2025-01"}})},
		"unknown kind":          {levers: lever("spec", set("kind", "other"))},
		"cleaning with a list":  {levers: lever("restore_record", set("values", map[string]any{"x": map[string]any{"argv": []string{"x"}}}))},
		"cleaning with no name": {levers: lever("restore_record", func(x map[string]any) { delete(x, "label") })},
		"joint": {levers: func(v map[string]any) {
			values := map[string]any{"sample": map[string]any{"argv": []string{"sample"}}, "spec": map[string]any{"argv": []string{"spec"}}}
			v["levers"] = append(v["levers"].([]any), map[string]any{"id": "joint", "kind": "model", "flag": "--joint", "values": values, "default": "sample"})
		}},
		"other stage":  {model: func(m map[string]any) { m["stage"].(map[string]any)["stage"] = 1 }},
		"two settings": {model: patch("--spec", "new", set("sample", "common_lag"))},
		"setting of another": {model: func(m map[string]any) {
			x := m["flags"].(map[string]any)
			x["--sample"].(map[string]any)["common_lag"] = x["--spec"].(map[string]any)["old"]
		}},
		"null setting": {model: patch("--spec", "old", set("terms", nil))},
		"other base":   {model: func(m map[string]any) { m["base"].(map[string]any)["sample"] = "common_lag" }},
	} {
		t.Run(name, func(t *testing.T) {
			_, e := turned(t, b, c.levers, c.model)
			denied(t, e)
		})
	}
	t.Run("no declaration", func(t *testing.T) {
		x := *b
		x.levers, x.commands, x.files = map[string]Lever{}, Levers{}, maps.Clone(b.files)
		delete(x.files, "model.json")
		denied(t, x.parseLevers())
	})
	// The numbers of a run are checked with levers that no base was read with.
	d, e := modelDecl(b.files["model.json"])
	must(t, e)
	l := b.levers["spec"]
	must(t, l.Declares(d))
	l.Values = maps.Clone(l.Values)
	l.Values["new"] = Value{Argv: l.Values["new"].Argv, MembershipColumns: map[string]string{"label_state": "x"}}
	denied(t, l.Declares(d))
	// Two levers cannot count on the same word, whichever is declared first.
	rename := func(x map[string]any) { x["text"], x["all"] = x["old"], x["new"]; delete(x, "old"); delete(x, "new") }
	words := func(m map[string]any) { rename(m["flags"].(map[string]any)["--spec"].(map[string]any)) }
	argv := []string{"--spec", "text", "--sample", "original"}
	for i, want := range []bool{true, false, false} {
		_, e := turned(t, b, func(v map[string]any) {
			lever("spec", func(x map[string]any) {
				x["default"], x["values"] = "text", map[string]any{"text": map[string]any{"argv": []string{"text"}}, "all": map[string]any{"argv": []string{"all"}}}
			})(v)
			rule := map[string]string{"label": "x", "dedupe": "x", "weights": "x", "missing": "x", "threshold": "x", "restore": "x"}
			enum := map[string]any{"id": "dedupe", "label": "x", "kind": "enum", "position": 3, "values": map[string]any{"text": map[string]any{"argv": "text", "rule": rule}}}
			switch list := v["levers"].([]any); i {
			case 1:
				v["levers"] = append([]any{enum}, list...)
			case 2:
				v["levers"] = append(list, enum)
			}
		}, words, argv...)
		if (e == nil) != want {
			t.Error(i, e)
		}
	}
	// Only the label can be left out.
	for name, edit := range map[string]func(map[string]any){"as it is": nil, "no label": lever("spec", func(x map[string]any) { delete(x, "label") })} {
		if _, e := turned(t, b, edit, nil); e != nil {
			t.Error(name, e)
		}
	}
}

func TestModelCommand(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	for name, argv := range map[string][]string{
		"twice":        {"--spec", "old", "--spec", "old"},
		"both forms":   {"--spec", "old", "--spec=old"},
		"no value":     {"--sample", "original", "--spec"},
		"empty":        {"--spec="},
		"unknown":      {"--spec", "none"},
		"flag instead": {"--spec", "--sample", "original"},
		"shorter":      {"--spe", "old"},
	} {
		if _, e := turned(t, b, nil, nil, argv...); e == nil {
			t.Errorf("%s: a command that cannot be read", name)
		}
	}
	for name, c := range map[string]struct {
		argv, want []string
		changes    []Change
	}{
		"in place":   {[]string{"--spec", "old", "--x"}, []string{"--spec", "new", "--x"}, []Change{{Lever: "spec", Old: "old", New: "new"}}},
		"one word":   {[]string{"--spec=old", "--x"}, []string{"--spec=new", "--x"}, []Change{{Lever: "spec", Old: "old", New: "new"}}},
		"left out":   {[]string{"--x"}, []string{"--x", "--spec", "new"}, []Change{{Lever: "spec", Old: "old", New: "new"}}},
		"to default": {[]string{"--spec", "new"}, []string{"--spec", "old"}, []Change{{Lever: "spec", Old: "new", New: "old"}}},
		"two": {[]string{"--spec", "old", "--restore-record", "n0008", "--sample=original"}, []string{"--spec", "new", "--restore-record", "n0008", "--sample=common_lag"},
			[]Change{{Lever: "sample", Old: "original", New: "common_lag"}, {Lever: "spec", Old: "old", New: "new"}}},
	} {
		x, e := turned(t, b, nil, nil, c.argv...)
		must(t, e)
		must(t, x.admitsModel(c.changes))
		if got := x.arguments(&Proposal{Input: Input{Scope: scopeModel, Changes: c.changes}})[2:]; !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
	b.levers["definition"] = Lever{ID: "definition", Kind: "option", Values: map[string]Value{"one": {}, "other": {}}}
	b.values["definition"] = "one"
	denied(t, b.admitsModel([]Change{{Lever: "definition", Old: "one", New: "other"}}))
}

func modelInput(base string, changes ...Change) Input {
	p := input(base, scopeModel, "", Change{})
	p.RequestID, p.Changes = sum(encode(changes))[:32], changes
	return p
}

func TestModelProposal(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	spec, sample := Change{Lever: "spec", Old: "old", New: "new"}, Change{Lever: "sample", Old: "original", New: "common_lag"}
	record := Change{Lever: "restore_record", Add: []string{"n0008"}}
	with := func(edit func(*Input), changes ...Change) Input {
		in := modelInput(f.base, changes...)
		edit(&in)
		return in
	}
	none := func(*Input) {}
	for name, in := range map[string]Input{
		"nothing":            with(none),
		"no change":          with(none, Change{Lever: "spec", Old: "old", New: "old"}),
		"unknown value":      with(none, Change{Lever: "spec", Old: "old", New: "none"}),
		"empty value":        with(none, Change{Lever: "spec", Old: "old"}),
		"other old value":    with(none, Change{Lever: "spec", Old: "new", New: "old"}),
		"no old value":       with(none, Change{Lever: "spec", New: "new"}),
		"unknown lever":      with(none, Change{Lever: "joint", Old: "sample", New: "spec"}),
		"one lever twice":    with(none, spec, spec),
		"one without change": with(none, spec, Change{Lever: "sample", Old: "original", New: "original"}),
		"with keys":          with(none, Change{Lever: "spec", Old: "old", New: "new", Add: []string{"n0008"}}),
		"with the cleaning":  with(none, spec, record),
		"only the cleaning":  with(none, record),
		"with parents":       with(func(in *Input) { in.Parents = []string{"a", "b"} }, spec),
		"with code":          with(func(in *Input) { in.Code = &Code{} }, spec),
		"with inputs":        with(func(in *Input) { in.Replace = []Replace{{}} }, spec),
		"judged on nothing":  with(func(in *Input) { in.Judgment = &Reference{ID: "x", Version: 1} }, spec),
		"scope of a record":  with(func(in *Input) { in.Scope = "record" }, spec),
		"scope of a batch":   with(func(in *Input) { in.Scope = "batch" }, spec),
		"scope of a sweep":   with(func(in *Input) { in.Scope = "sweep" }, spec),
	} {
		t.Run(name, func(t *testing.T) {
			if p, e := f.Propose(in); e == nil {
				t.Fatalf("%+v", p)
			}
		})
	}
	// The order in which the levers are given does not make another proposal.
	in := modelInput(f.base, spec, sample)
	p := f.propose(t, in)
	in.Changes = []Change{sample, spec}
	if again := f.propose(t, in); again.ID != p.ID || !reflect.DeepEqual(p.Changes, in.Changes) || !p.asked(in) {
		t.Fatalf("%+v", again)
	}
	read, e := ParseProposal(encode(p), p.ID, f.study)
	must(t, e)
	if !reflect.DeepEqual(read.Changes, in.Changes) {
		t.Fatal(read)
	}
	// Two cleanings make a cell. A model has its own tables.
	other := f.propose(t, modelInput(f.base, spec))
	cell := input(f.base, "cell", "", Change{})
	cell.Changes, cell.Parents = nil, []string{other.ID, f.propose(t, modelInput(f.base, sample)).ID}
	_, e = f.Propose(cell)
	denied(t, e)
}

// What a preview shows of a model has to follow from the levers that it turns.
func TestModelConfined(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	cut := func(level, key, column, cell string) func(tables) {
		return func(x tables) {
			rows := maps.Clone(x[level])
			if rows[key] = maps.Clone(rows[key]); column == "" {
				delete(rows, key)
			} else {
				rows[key][column] = cell
			}
			x[level] = rows
		}
	}
	const unit = "a01-2025-03"
	both := func(x tables) { cut("sample", unit, "", "")(x); cut("unit", unit, "in_sample", "0")(x) }
	for name, c := range map[string]struct {
		change Change
		edit   func(tables)
		in     bool
		sample bool
	}{
		"same":           {Change{Lever: "spec", New: "new"}, func(tables) {}, true, false},
		"spec":           {Change{Lever: "spec", New: "new"}, both, true, true},
		"sample":         {Change{Lever: "sample", New: "common_lag"}, both, true, true},
		"products":       {Change{Lever: "products", New: "reselect"}, both, true, true},
		"vcov":           {Change{Lever: "vcov", New: "iid"}, both, false, true},
		"engine":         {Change{Lever: "engine", New: "python"}, both, false, true},
		"counted unit":   {Change{Lever: "sample", New: "common_lag"}, cut("unit", unit, "denominator", "1"), false, false},
		"unit gone":      {Change{Lever: "sample", New: "common_lag"}, cut("unit", unit, "", ""), false, false},
		"counted record": {Change{Lever: "sample", New: "common_lag"}, cut("membership", "n0008", "kept", "1"), false, false},
		"record gone":    {Change{Lever: "sample", New: "common_lag"}, cut("membership", "n0008", "", ""), false, false},
	} {
		t.Run(name, func(t *testing.T) {
			next := maps.Clone(b.data)
			c.edit(next)
			v := &Preview{Status: "succeeded", Counts: map[string]int{}}
			b.diff(&Proposal{Input: Input{Scope: scopeModel, Changes: []Change{c.change}}}, v, next)
			reached := slices.ContainsFunc(v.Downstream, func(d Downstream) bool { return d.ID == "f-sample" })
			if v.InScope != c.in || reached != c.sample || !slices.ContainsFunc(v.Downstream, func(d Downstream) bool { return d.ID == "f-est" }) {
				t.Fatal(v.InScope, v.Outside, v.Downstream)
			}
			if slices.ContainsFunc(v.Downstream, func(d Downstream) bool { return d.ID == "f-agg" }) {
				t.Fatal("the counts do not follow from a model", v.Downstream)
			}
		})
	}
}
