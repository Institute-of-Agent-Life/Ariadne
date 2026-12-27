package estmodel

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

const appRoot = "../../examples/p07-app/"

// The archived group check of the sample is an ordinary run of the base model, and
// its definition has the digest that the independent checker expects.
func TestGroupCheckRun(t *testing.T) {
	t.Parallel()
	runs := t.TempDir()
	open := func(manifest string) *Model {
		id, e := app.Archive("../..", runs, app.Case{Manifest: manifest})
		t04.Must(t, e)
		m, e := Open(runs, id)
		t04.Must(t, e)
		return m
	}
	m, plain := open("main-r"), open("s001")
	var want struct {
		Main struct {
			Report struct {
				Name   string `json:"name"`
				SHA256 string `json:"definition_sha256"`
			}
		}
	}
	t04.Must(t, json.Unmarshal(t04.Read(t, appRoot+"expected.json"), &want))
	c := m.GroupCheck
	if c == nil || c.Name != want.Main.Report.Name || c.SHA256 != want.Main.Report.SHA256 {
		t.Fatalf("%+v", c)
	}
	if len(c.Joint) != 5 || c.Joint[2].Basis != (Basis{Field: "developer", Value: "dev3"}) || c.Joint[4].Basis.Researcher.Products[1] != "a03" || c.Limit != 4 ||
		*c.Clean != (Swap{"dedupe", "all"}) || !c.Loo.Asks("a11") || c.Loo.Asks("a12") {
		t.Fatalf("%+v", c)
	}
	id, e := app.Archive("../..", runs, app.Case{Manifest: "s002", Files: map[string]func([]byte) []byte{
		"model.json": app.Swap(`"groupchecks": {`, `"groupchecks": {"": {"loo":"all","clean":null,"joint":[],"joint_limit":0},`)}})
	t04.Must(t, e)
	if m, e := Open(runs, id); e == nil || !strings.Contains(e.Error(), "groupchecks") {
		t.Error("an ordinary run got a check that has no name", m, e)
	}
	if plain.GroupCheck != nil || string(t04.JSON(t, m.Expected)) != string(t04.JSON(t, plain.Expected)) {
		t.Fatal("a group check changed the model", plain.GroupCheck, m.Expected)
	}
}

func TestGroupCheckFlag(t *testing.T) {
	t.Parallel()
	command := func(patch string, argv ...string) (map[string]string, error) {
		decl := Declaration{Base: Settings{Outcome: "price", Terms: []string{"cost"}, Sample: "all", Products: "p", Engine: "calc", Inference: Inference{SEType: "robust"}}}
		var p Patch
		t04.Must(t, json.Unmarshal([]byte(patch), &p))
		decl.Flags = map[string]map[string]Patch{"--groupcheck": {"main": p}}
		_, flags, _, e := derive(decl, []baseline.Step{{Pipeline: [][]string{append([]string{"calc"}, argv...)}}}, branch.Levers{}, nil)
		return flags, e
	}
	flags, e := command(`{"groupcheck":"main"}`, "--groupcheck", "main")
	t04.Must(t, e)
	if flags["--groupcheck"] != "main" {
		t.Fatal(flags)
	}
	for _, patch := range []string{`{"groupcheck":"other"}`, `{"groupcheck":null}`, `{"sample":"all"}`, `{"groupcheck":"main","sample":"all"}`, `{"groupcheck":["main"]}`} {
		if _, e = command(patch); e == nil || !strings.Contains(e.Error(), "flags.--groupcheck.main") {
			t.Error(patch, e)
		}
	}
	if _, e = command(`{"groupcheck":"main"}`, "--groupcheck", "other"); e == nil || !strings.Contains(e.Error(), "argv.--groupcheck") {
		t.Error("undeclared name", e)
	}
}

func TestGroupCheckDefinitions(t *testing.T) {
	t.Parallel()
	const good = `{"loo":"all","clean":null,"joint":[{"id":"g","basis":{"researcher":{"products":["a","b"],"reason":"a < b & c"}}}],"joint_limit":1}`
	d := Declaration{Flags: map[string]map[string]Patch{"--groupcheck": {"main": nil}}}
	read := func(definition string) (*GroupCheck, error) {
		all, e := GroupChecks([]byte(`{"groupchecks":{"main":`+definition+`}}`), d)
		return all["main"], e
	}
	c, e := read(good)
	t04.Must(t, e)
	// sha256 of json.dumps(x, sort_keys=True, ensure_ascii=False, separators=(",", ":")) in Python
	if want := "84e2388c12f1f8f013caa538f6191da36f62412d5d8e5c8ba978d79eae51389c"; c.SHA256 != want || !c.Loo.All || !c.Loo.Asks("z") {
		t.Errorf("%+v", c)
	}
	spaced, e := read(`{ "joint_limit": 1, "joint": [{"basis":{"researcher":{"reason":"a \u003c b & c","products":["a","b"]}},"id":"g"}], "clean": null, "loo": "all"}`)
	t04.Must(t, e)
	if spaced.SHA256 != c.SHA256 {
		t.Error("the digest depends on the spelling")
	}
	cases := map[string][3]string{
		"loo missing":          {`"loo":"all",`, ``, ".loo"},
		"loo null":             {`"loo":"all"`, `"loo":null`, ".loo"},
		"loo another word":     {`"loo":"all"`, `"loo":"some"`, ""},
		"loo twice":            {`"loo":"all"`, `"loo":["a","a"]`, ".loo"},
		"loo empty name":       {`"loo":"all"`, `"loo":[""]`, ".loo"},
		"clean missing":        {`"clean":null,`, ``, ".clean"},
		"clean without value":  {`"clean":null`, `"clean":{"lever":"x"}`, ".clean"},
		"joint null":           {`[{"id":"g","basis":{"researcher":{"products":["a","b"],"reason":"a < b & c"}}}]`, `null`, ".joint"},
		"limit missing":        {`,"joint_limit":1`, ``, ".joint_limit"},
		"limit negative":       {`"joint_limit":1`, `"joint_limit":-1`, ".joint_limit"},
		"limit broken":         {`"joint_limit":1`, `"joint_limit":1.5`, ""},
		"no reason":            {`"reason":"a < b & c"`, `"reason":" "`, ".joint.g"},
		"no products":          {`["a","b"]`, `[]`, ".joint.g"},
		"products twice":       {`["a","b"]`, `["a","a"]`, ".joint.g"},
		"two bases":            {`{"researcher"`, `{"field":"x","value":"y","researcher"`, ".joint.g"},
		"no basis":             {`"basis"`, `"base"`, ""},
		"no id":                {`"id":"g",`, ``, ".joint"},
		"id twice":             {`"joint":[`, `"joint":[{"id":"g","basis":{"field":"x","value":"y"}},`, ".joint"},
		"field without value":  {`"joint":[`, `"joint":[{"id":"h","basis":{"field":"x"}},`, ".joint.h"},
		"unknown member":       {`"clean":null`, `"clean":null,"note":1`, ""},
		"member twice":         {`"clean":null`, `"clean":null,"clean":null`, ""},
		"definition of nobody": {good, `null`, ""},
	}
	for name, x := range cases {
		if strings.Count(good, x[0]) != 1 {
			t.Fatal("anchor", name)
		}
		var bad *Error
		if _, e := read(strings.Replace(good, x[0], x[1], 1)); e == nil {
			t.Error(name, "was taken")
		} else if bad = e.(*Error); name != "member twice" && !slices.Equal(bad.Fields, []string{"groupchecks.main" + x[2]}) {
			t.Error(name, e)
		}
	}
	// One that no command names has to be sound as well, and one that a flag names has to be there.
	if _, e = GroupChecks([]byte(`{"groupchecks":{"main":`+good+`,"spare":{}}}`), d); e == nil || !strings.Contains(e.Error(), "groupchecks.spare") {
		t.Error("unused definition", e)
	}
	for _, name := range []string{``, ` `, ` spare`, `a\u200bb`} {
		if _, e = GroupChecks([]byte(`{"groupchecks":{"main":`+good+`,"`+name+`":`+good+`}}`), d); e == nil || !strings.Contains(e.Error(), "groupchecks.") {
			t.Errorf("the name %q was taken: %v", name, e)
		}
	}
	if _, e = GroupChecks([]byte(`{}`), d); e == nil || !strings.Contains(e.Error(), "groupchecks.main") {
		t.Error("no definition", e)
	}
	if all, e := GroupChecks([]byte(`{"groupchecks":{"spare":{}}}`), Declaration{}); e != nil || len(all) != 0 {
		t.Error("a declaration without the flag", all, e)
	}
}
