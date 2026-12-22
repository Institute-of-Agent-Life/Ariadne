package estmodel

import (
	"encoding/json"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

func TestParseDesign(t *testing.T) {
	good := `{"intercept":false,"correction":"none","terms":[{"name":"x","factors":[{"column":"x","power":1}]},{"name":"xw","factors":[{"column":"x","power":1},{"column":"w","power":1}]},{"name":"x2","factors":[{"column":"x","power":2}]}]}`
	d, err := Declaration{Design: json.RawMessage(good)}.ParseDesign()
	if err != nil || *d.Intercept || len(d.Terms) != 3 {
		t.Fatal(d, err)
	}
	for i, want := range []string{"linear", "interaction", "square"} {
		if got := d.Terms[i].Kind(); got != want {
			t.Fatal(got)
		}
	}
	for _, none := range []string{"", "null"} {
		if d, err = (Declaration{Design: json.RawMessage(none)}).ParseDesign(); d != nil || err != nil {
			t.Fatal(d, err)
		}
	}
	for _, bad := range []string{
		`[]`, `{}`,
		`{"correction":"none","terms":[{"name":"x","factors":[{"column":"x","power":1}]}]}`,
		`{"intercept":false,"correction":"hc3","terms":[{"name":"x","factors":[{"column":"x","power":1}]}]}`,
		`{"intercept":false,"correction":"none","terms":[]}`,
		`{"intercept":false,"correction":"none","terms":[{"name":"x","factors":[]}]}`,
		`{"intercept":false,"correction":"none","terms":[{"name":"x","factors":[{"column":"x","power":3}]}]}`,
		`{"intercept":false,"correction":"none","terms":[{"name":"x","factors":[{"column":"x","power":0}]}]}`,
		`{"intercept":false,"correction":"none","terms":[{"name":"x","factors":[{"column":"x","power":1},{"column":"x","power":1}]}]}`,
		`{"intercept":false,"correction":"none","terms":[{"name":"x","factors":[{"column":"x","power":1}]},{"name":"x","factors":[{"column":"z","power":1}]}]}`,
		`{"intercept":false,"correction":"none","terms":[{"name":"x\u200b","factors":[{"column":"x","power":1}]}]}`,
		`{"intercept":false,"intercept":true,"correction":"none","terms":[{"name":"x","factors":[{"column":"x","power":1}]}]}`,
		`{"intercept":false,"correction":"none","terms":[{"name":"x","factors":[{"column":"x","power":1}]}],"candidates":[{"name":"","factors":[{"column":"x","power":1}]}]}`,
	} {
		if _, err := (Declaration{Design: json.RawMessage(bad)}).ParseDesign(); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestLegible(t *testing.T) {
	for s, want := range map[string]bool{"x": true, "產品 A": true, "": false, " x": false, "x\u200b": false, "x\u00a0y": false, "x\n": false, "\ufffd": false, "x\u202ey": false} {
		if Legible(s) != want {
			t.Fatalf("%q", s)
		}
	}
}

// A diagnosis reads what Check refuses only because there is no estimate. A
// report that fits neither is refused by both.
func TestOpenDeclared(t *testing.T) {
	t.Parallel()
	f := t04.New(t)
	in := func(code string) t04.Edit { return func(t *testing.T, s t04.Source) { s.Report(t, code) } }
	f.Load(t, "A")
	f.Add(t, "sample", "A", in(`report["sample"] = "other"`))
	f.Add(t, "claim", "A", in(`report["inference"].update(state="not_estimable",reason="absorbed_by_fe")`))
	f.Failed(t, "failed", "A", func(t *testing.T, s t04.Source) {
		s.Script(t, `    (OUT/"model.json")`, `    import atexit; atexit.register(lambda: __import__("os")._exit(7))
    (OUT/"model.json")`)
	}, "exit")
	open := func(name string) (*Declared, error, error) {
		v, err := Archive(f.Runs, f.IDs[name])
		t04.Must(t, err)
		defer v.Close()
		d, err := OpenDeclared(v)
		_, strict := Check(v)
		return d, err, strict
	}
	d, err, strict := open("A")
	if err != nil || strict != nil || d.State != Estimated || d.Model.Report.Inference.Estimate == "" {
		t.Fatal(d, err, strict)
	}
	for _, name := range []string{"sample", "claim"} {
		if _, err, _ = open(name); err == nil {
			t.Fatal("accepted", name)
		}
	}
	d, err, strict = open("failed")
	if err != nil || strict == nil || d.State != Failed || d.Model.Report.Inference.Estimate != "" {
		t.Fatal(d, err, strict)
	}
}

// The new member changes nothing for whoever does not read it.
func TestDesignIsOnlyRead(t *testing.T) {
	t.Parallel()
	f := t04.New(t)
	f.Load(t, "A")
	f.Add(t, "design", "A", func(t *testing.T, s t04.Source) {
		s.Replace(t, "model.json", `"schema"`, `"design": {"anything": 1}, "schema"`)
	})
	read := func(name string) *Model {
		var m *Model
		v, err := Archive(f.Runs, f.IDs[name])
		t04.Must(t, err)
		defer v.Close()
		m, err = Check(v)
		t04.Must(t, err)
		return m
	}
	a, b := read("A"), read("design")
	if string(t04.JSON(t, a.Expected)) != string(t04.JSON(t, b.Expected)) || string(t04.JSON(t, a.Report)) != string(t04.JSON(t, b.Report)) {
		t.Fatal("a design changed the model")
	}
}
