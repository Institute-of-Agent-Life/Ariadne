package branch

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	batch := func(flag string) func(map[string]any) {
		return set("batch", map[string]any{"flag": flag, "file": "data/panel.csv", "units": []string{"z99-2025-01"}})
	}
	patch := func(flag, name string, edit func(map[string]any)) func(map[string]any) {
		return func(m map[string]any) {
			edit(m["flags"].(map[string]any)[flag].(map[string]any)[name].(map[string]any))
		}
	}
	checked := func(m map[string]any) {
		m["flags"].(map[string]any)["--groupcheck"] = map[string]any{"main": map[string]any{"groupcheck": "main"}}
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
		"flag of the batch":     {levers: batch("--spec")},
		"unknown kind":          {levers: lever("spec", set("kind", "other"))},
		"cleaning with a list":  {levers: lever("restore_record", set("values", map[string]any{"x": map[string]any{"argv": []string{"x"}}}))},
		"cleaning with no name": {levers: lever("restore_record", func(x map[string]any) { delete(x, "label") })},
		"joint": {levers: func(v map[string]any) {
			values := map[string]any{"sample": map[string]any{"argv": []string{"sample"}}, "spec": map[string]any{"argv": []string{"spec"}}}
			v["levers"] = append(v["levers"].([]any), map[string]any{"id": "joint", "kind": "model", "flag": "--joint", "values": values, "default": "sample"})
		}},
		"group check": {model: checked, levers: func(v map[string]any) {
			values := map[string]any{"main": map[string]any{"argv": []string{"main"}}}
			v["levers"] = append(v["levers"].([]any), map[string]any{"id": "groups", "kind": "model", "flag": "--groupcheck", "values": values, "default": "main"})
		}},
		// The preview has to be the command of the run, whatever a script takes for a flag.
		"short flag of the preview": {levers: func(v map[string]any) { v["preview"].(map[string]any)["append"] = []string{"--spe", "old"} }},
		"short joint":               {levers: func(v map[string]any) { v["preview"].(map[string]any)["append"] = []string{"--joi=spec"} }},
		"short flag of the batch":   {levers: batch("--sam")},
		"batch with a value":        {levers: batch("--spec=new")},
		"short batch, a value":      {levers: batch("--spe=new")},
		"short flag of a cleaning":  {levers: lever("restore_record", set("flag", "--spe"))},
		"short joint of a cleaning": {levers: lever("restore_record", set("flag", "--joi"))},

		"other stage":  {model: func(m map[string]any) { m["stage"].(map[string]any)["stage"] = 1 }},
		"two settings": {model: patch("--spec", "new", set("sample", "common_lag"))},
		"setting of another": {model: func(m map[string]any) {
			x := m["flags"].(map[string]any)
			x["--sample"].(map[string]any)["common_lag"] = x["--spec"].(map[string]any)["old"]
		}},
		"null setting":  {model: patch("--spec", "new", set("terms", nil))},
		"other flag":    {model: func(m map[string]any) { m["flags"].(map[string]any)["--more"] = map[string]any{} }},
		"id of another": {levers: lever("spec", set("id", "sample"))},
		"other base":    {model: func(m map[string]any) { m["base"].(map[string]any)["sample"] = "common_lag" }},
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
	// A check of groups changes no setting, so it needs no lever.
	x, e := turned(t, b, nil, checked, "--spec", "old", "--groupcheck", "main")
	must(t, e)
	x.history = &baseline.Derivation{Mode: "run"}
	p := &Proposal{Input: Input{Scope: scopeModel, Changes: []Change{{Lever: "spec", Old: "old", New: "new"}}}}
	must(t, x.admitsCommand(p))
	if got := x.arguments(p)[2:]; !slices.Equal(got, []string{"--spec", "new", "--groupcheck", "main"}) {
		t.Error(got)
	}
	// A flag that no lever turns could change the model without a trace.
	for id := range want {
		t.Run("without "+id, func(t *testing.T) {
			_, e := turned(t, b, func(v map[string]any) {
				v["levers"] = slices.DeleteFunc(v["levers"].([]any), func(x any) bool { return x.(map[string]any)["id"] == id })
			}, nil)
			denied(t, e)
		})
	}
	t.Run("not a support file", func(t *testing.T) {
		x, e := turned(t, b, nil, nil, "--spec", "old")
		must(t, e)
		for i := range x.manifest.Files {
			if x.manifest.Files[i].Path == "model.json" {
				x.manifest.Files[i].Role = "input"
			}
		}
		x.levers, x.commands = map[string]Lever{}, Levers{}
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
	l.Values = maps.Clone(b.levers["spec"].Values)
	l.Values[""] = l.Values["new"]
	delete(l.Values, "new")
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
	for name, edit := range map[string]func(map[string]any){"as it is": nil, "no label": lever("spec", func(x map[string]any) { delete(x, "label") }), "batch": batch("--with-batch")} {
		if _, e := turned(t, b, edit, nil); e != nil {
			t.Error(name, e)
		}
	}
}

// A field has one spelling. The names of values are data, and two can differ in case.
func TestLeverSpelling(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	plain := string(encode(tree(b.files["levers.json"])))
	read := func(levers string) error {
		x := *b
		x.levers, x.commands, x.files = map[string]Lever{}, Levers{}, maps.Clone(b.files)
		x.files["levers.json"] = []byte(levers)
		return x.parseLevers()
	}
	must(t, read(plain))
	const words, one, flag = `{"argv":["new"]}`, `"default":"old"`, `"flag":"--spec"`
	for _, c := range [][2]string{
		{words, `{"argv":["other"],"ARGV":"new"}`}, {words, `{"ARGV":"new","argv":["other"]}`},
		{words, `{"argv":["new"],"Argv":["new"]}`}, {words, `{"Argv":["new"]}`},
		{one, `"default":"new","Default":"old"`}, {one, `"Default":"old","default":"new"`}, {one, `"Default":"old"`},
		{flag, `"flag":"--sample","Flag":"--spec"`}, {flag, `"Flag":"--spec","flag":"--sample"`}, {flag, `"FLAG":"--spec"`},
		{`"gap_exit":3`, `"gap_exit":3,"Gap_Exit":3`},
		{`"flag":"--restore-record"`, `"flag":"--restore-record","Domain":"record"`},
	} {
		if strings.Count(plain, c[0]) != 1 {
			t.Fatal(c[0])
		}
		if read(strings.Replace(plain, c[0], c[1], 1)) == nil {
			t.Error(c[1])
		}
	}
	var a Argument
	for raw, want := range map[string]Argument{`["one"]`: {"one", true}, `"one"`: {"one", false}, `null`: {}} {
		for range 2 { // whatever was there before
			must(t, json.Unmarshal([]byte(raw), &a))
			if a != want {
				t.Error(raw, a)
			}
			a = Argument{"other", !want.List}
		}
	}
	if _, e = turned(t, b, lever("spec", func(x map[string]any) {
		x["values"].(map[string]any)["New"] = map[string]any{"argv": []string{"New"}}
	}), func(m map[string]any) {
		m["flags"].(map[string]any)["--spec"].(map[string]any)["New"] = map[string]any{"terms": []string{"lag_active", "x"}}
	}); e != nil {
		t.Error(e)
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
		"in place":   {[]string{"--spec", "old", "x"}, []string{"--spec", "new", "x"}, []Change{{Lever: "spec", Old: "old", New: "new"}}},
		"one word":   {[]string{"--spec=old", "x"}, []string{"--spec=new", "x"}, []Change{{Lever: "spec", Old: "old", New: "new"}}},
		"left out":   {[]string{"-"}, []string{"-", "--spec", "new"}, []Change{{Lever: "spec", Old: "old", New: "new"}}},
		"to default": {[]string{"--spec", "new"}, []string{"--spec", "old"}, []Change{{Lever: "spec", Old: "new", New: "old"}}},
		"two": {[]string{"--spec", "old", "--restore-record", "n0008", "--sample=original"}, []string{"--spec", "new", "--restore-record", "n0008", "--sample=common_lag"},
			[]Change{{Lever: "sample", Old: "original", New: "common_lag"}, {Lever: "spec", Old: "old", New: "new"}}},
	} {
		x, e := turned(t, b, nil, nil, c.argv...)
		must(t, e)
		x.history = &baseline.Derivation{Mode: "run"}
		if slices.Contains(c.argv, "--restore-record") {
			x.history.Changes = []Change{{Lever: "restore_record", Add: []string{"n0008"}}}
		}
		must(t, x.admitsModel(c.changes))
		p := &Proposal{Input: Input{Scope: scopeModel, Changes: c.changes}}
		must(t, x.admitsCommand(p))
		if got := x.arguments(p)[2:]; !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
	// The cleaning can start from these commands. A model cannot, because the check of
	// the numbers refuses them.
	for name, argv := range map[string][]string{
		"unknown flag":             {"--x"},
		"unknown flag, one word":   {"--spec=old", "--x=1"},
		"unknown value of joint":   {"--joint", "other"},
		"a preview":                {"--preview"},
		"a record nobody restored": {"--restore-record", "n0008"},
	} {
		x, e := turned(t, b, nil, nil, argv...)
		must(t, e)
		e = x.admitsCommand(&Proposal{Input: Input{Scope: scopeModel, Changes: []Change{{Lever: "spec", Old: "old", New: "new"}}}})
		if flag, _, _ := strings.Cut(argv[len(argv)-1], "="); !errors.Is(e, ErrInvalid) || strings.HasPrefix(flag, "--") && !strings.Contains(e.Error(), flag) {
			t.Errorf("%s: %v", name, e)
		}
	}
	x, e := turned(t, b, nil, func(m map[string]any) {
		engines := m["engines"].(map[string]any)
		engines["r"].(map[string]any)["probe"] = engines["python"].(map[string]any)["probe"]
	}, "--spec", "old")
	must(t, e)
	if e = x.admitsCommand(&Proposal{Input: Input{Scope: scopeModel}}); !errors.Is(e, ErrInvalid) || !strings.Contains(e.Error(), "engines.r.probe") {
		t.Error(e)
	}
	// A fault of an option that nobody used does not hide which model a command says.
	d, want := b.model, b.model.Base
	d.Flags = maps.Clone(d.Flags)
	d.Flags["--more"] = nil
	d.Apply(&want, "--spec", "new")
	steps := []baseline.Step{{Name: b.commands.Step, Pipeline: [][]string{{"run", "--spec", "new"}}}}
	if c, issues := b.commands.Command(d, steps, nil); !slices.Equal(issues, []string{"flags.--more"}) || !reflect.DeepEqual(c.Settings, want) {
		t.Error(issues, c.Settings)
	}
	b.levers["definition"] = Lever{ID: "definition", Kind: "option", Values: map[string]Value{"one": {}, "other": {}}}
	b.values["definition"] = "one"
	if e := b.admitsModel([]Change{{Lever: "definition", Old: "one", New: "other"}}); e == nil || !strings.Contains(e.Error(), "只能改模型杠杆") {
		t.Fatal(e)
	}
}

// Two values can be one setting under two names. Nothing changes between them.
func TestModelSetting(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	for flag, c := range map[string]struct{ id, old, now, field string }{
		"--spec": {"spec", "old", "new", "terms"}, "--vcov": {"vcov", "cluster_app", "hc1", "inference"}, "--engine": {"engine", "r", "python", "engine"},
	} {
		same := func(m map[string]any) {
			x := m["flags"].(map[string]any)[flag].(map[string]any)
			x[c.now] = map[string]any{c.field: x[c.old].(map[string]any)[c.field]}
		}
		changes := []Change{{Lever: c.id, Old: c.old, New: c.now}}
		must(t, b.admitsModel(changes))
		x, e := turned(t, b, nil, same)
		must(t, e)
		if e = x.admitsModel(changes); !errors.Is(e, ErrScope) || !strings.Contains(e.Error(), "同一设定") {
			t.Error(flag, e)
		}
		// Another lever that does change something does not make up for it.
		changes = append(changes, Change{Lever: "sample", Old: "original", New: "common_lag"})
		slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Lever, b.Lever) })
		must(t, b.admitsModel(changes))
		if e = x.admitsModel(changes); !errors.Is(e, ErrScope) || !strings.Contains(e.Error(), "同一设定") {
			t.Error(flag, e)
		}
	}
}

func TestCleaningValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind   string
		change Change
		argv   []string
		ok     bool
	}{
		{"option", Change{New: "full"}, []string{"full"}, true},
		{"option", Change{New: "full"}, nil, false},
		{"option", Change{New: "full"}, []string{"other"}, false},
		{"option", Change{New: "full"}, []string{"full", "full"}, false},
		{"option", Change{New: "default"}, []string{"default"}, false},
		{"option", Change{New: "default"}, nil, true},
		{"set", Change{Base: []string{"x", "y"}, Remove: []string{"y"}, Add: []string{"z"}}, []string{"z", "x"}, true},
		{"set", Change{Base: []string{"x", "y"}, Remove: []string{"y"}, Add: []string{"z"}}, []string{"z", "y"}, false},
		{"set", Change{Base: []string{"x"}, Add: []string{"x"}}, []string{"x", "x"}, false},
	} {
		l := Lever{ID: "clean", Kind: tc.kind, Default: "default"}
		tc.change.Lever = l.ID
		x := &baseline.Derivation{Mode: "run", Changes: []Change{tc.change}}
		if checkCleaning(l, tc.argv, x) != tc.ok {
			t.Error(tc)
		}
		if len(tc.argv) > 0 {
			x.Mode = "preview"
			if checkCleaning(l, tc.argv, x) {
				t.Fatal("preview accepted")
			}
			x.Mode = "run"
			x.Changes[0].Lever = "other"
			if checkCleaning(l, tc.argv, x) {
				t.Fatal("unbound lever accepted")
			}
		}
	}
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
	said := map[string]string{"unknown value": "没有声明", "empty value": "没有声明", "one lever twice": "每个一次"}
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
			if p, e := f.Propose(in); e == nil || !strings.Contains(e.Error(), said[name]) {
				t.Fatalf("%+v %v", p, e)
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

// A run that was cut off after its archive was written is the answer to the same request.
func TestModelResumed(t *testing.T) {
	t.Parallel()
	f := modelled(t, nil)
	in := modelInput(f.base, Change{Lever: "vcov", Old: "cluster_app", New: "hc1"})
	p := f.propose(t, in)
	req := f.authorize(t, p)
	f.interrupt = stopAt("published")
	if _, e := f.Run(req); !errors.Is(e, errStopped) {
		t.Fatal(e)
	}
	f.reopen(t)
	x := f.execute(t, req, 0)
	if again := f.execute(t, req, 0); again.Run != x.Run || f.propose(t, in).ID != p.ID {
		t.Fatal(x, again)
	}
	runs, e := filepath.Glob(filepath.Join(f.runs, "*", "run.json"))
	must(t, e)
	if len(runs) != 2 {
		t.Fatal(runs)
	}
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
				if rows[key] == nil {
					rows[key] = row{}
				}
				rows[key][column] = cell
			}
			x[level] = rows
		}
	}
	const unit = "a01-2025-03"
	both := func(x tables) { cut("sample", unit, "", "")(x); cut("unit", unit, "in_sample", "0")(x) }
	// add puts a unit into the sample that the base left out.
	add := func(key string) func(tables) {
		return func(x tables) { cut("sample", key, "unit", key)(x) }
	}
	var out string
	for _, k := range sorted(b.data["unit"]) {
		if b.data["sample"][k] == nil {
			out = k
		}
	}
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
		"entered":        {Change{Lever: "products", New: "reselect"}, func(x tables) { add(out)(x); cut("unit", out, "in_sample", "1")(x) }, true, true},
		// The list of the sample and the units have to say the same.
		"left, no mark":           {Change{Lever: "sample", New: "common_lag"}, func(x tables) { both(x); cut("unit", unit, "in_sample", "")(x) }, true, true},
		"left, still marked":      {Change{Lever: "sample", New: "common_lag"}, cut("sample", unit, "", ""), false, true},
		"entered, not marked":     {Change{Lever: "products", New: "reselect"}, add(out), false, true},
		"marked, not left":        {Change{Lever: "sample", New: "common_lag"}, cut("unit", unit, "in_sample", "0"), false, false},
		"marked again":            {Change{Lever: "sample", New: "common_lag"}, cut("unit", out, "in_sample", ""), false, false},
		"marked in another way":   {Change{Lever: "sample", New: "common_lag"}, func(x tables) { both(x); cut("unit", unit, "in_sample", "no")(x) }, false, true},
		"sampled without a unit":  {Change{Lever: "products", New: "reselect"}, add("z99-2025-01"), false, true},
		"weight of a kept sample": {Change{Lever: "sample", New: "common_lag"}, cut("sample", unit, "weight", "2"), false, false},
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
	// A fault that the base has too is still one, and so is one that the change hides. A base
	// can have its own way to mark what it left out.
	for name, c := range map[string]struct {
		base, next func(tables)
		outside    []string
	}{
		"kept, not marked":     {cut("unit", unit, "in_sample", "0"), nil, []string{unit}},
		"left, not marked":     {cut("unit", unit, "in_sample", "0"), cut("sample", unit, "", ""), []string{unit}},
		"kept, without a unit": {cut("unit", unit, "", ""), nil, []string{unit}},
		"left out, marked":     {cut("unit", out, "in_sample", "1"), nil, []string{out}},
		"left out, no mark":    {cut("unit", out, "in_sample", ""), nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			x := *b
			x.data = maps.Clone(b.data)
			c.base(x.data)
			next := maps.Clone(x.data)
			if c.next != nil {
				c.next(next)
			}
			v := &Preview{Status: "succeeded", Counts: map[string]int{}}
			x.diff(&Proposal{Input: Input{Scope: scopeModel, Changes: []Change{{Lever: "sample", New: "common_lag"}}}}, v, next)
			if !slices.Equal(v.Outside, c.outside) || v.InScope != (c.outside == nil) {
				t.Fatal(v.InScope, v.Outside)
			}
		})
	}
}
