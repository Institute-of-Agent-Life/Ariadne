package studydecl

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	auditJSON = `{"schema":"ariadne.audit/v1","time":{"column":"month","format":"YYYY-MM","range":["2025-01","2025-08"]},
"candidates":{"table":"data/panel.csv","key":"unit","entity":"app","time":"month"},
"sources":[{"id":"activity","table":"data/activity.csv","key":["app","month"],"values":["active"],"label":{"product":"app","month":"month"},
"from":{"by":"month","files":{"2025-01":"data/exports/2025-01.csv"},"key":["app"],"values":["active"]}}],
"frame":{"file":"out/frame.csv","key":"unit"},"note":"more"}`
	modelJSON = `{"schema":"ariadne.model-decl/v1","output":"out/model.json","stage":{"step":0,"stage":0},
"base":{"outcome":"y","terms":["x"],"fixed_effects":[],"weights":null,"sample":"all","inference":{"se_type":"hc1","cluster":null},"engine":"r","products":"all"},
"flags":{"--sample":{"all":{"sample":"all"}}},"engines":{"r":{"probe":"r","argv":["r"],"version":"1","files":[]}},
"products":{"table":"data/products.csv","key":"app","lists":{"all":{"column":"in_original"}}},
"variables":{"x":{"unit":"x","scale":0.01},"l":{"lag":{"source":"activity","value":"active","step":1}}},"samples":{"all":{"require":[]}},"note":"more"}`
)

// A name in other letters is refused alone and next to the right one. Otherwise
// one reader takes its value and another does not see it.
func TestNames(t *testing.T) {
	t.Parallel()
	for name, x := range map[string]struct {
		raw  string
		read func(string) (any, error)
		keys []string
	}{
		"audit": {auditJSON, func(s string) (any, error) { return Audit([]byte(s)) }, []string{
			"schema", "time", "column", "format", "range", "candidates", "table", "entity", "sources", "id", "values", "label", "product", "from", "by", "files", "frame", "file"}},
		"model": {modelJSON, func(s string) (any, error) { return Model([]byte(s)) }, []string{
			"schema", "output", "stage", "step", "base", "outcome", "terms", "weights", "inference", "se_type", "flags", "engines", "probe", "argv",
			"products", "table", "lists", "column", "variables", "unit", "scale", "lag", "source", "samples", "require"}},
	} {
		good, e := x.read(x.raw)
		if e != nil {
			t.Fatal(name, e)
		}
		for _, key := range x.keys {
			i := strings.Index(x.raw, `"`+key+`":`)
			if i < 0 {
				t.Fatal("fixture mismatch", key)
			}
			other := strings.ToUpper(key[:1]) + key[1:]
			rest := x.raw[i+len(key)+2:]
			for kind, raw := range map[string]string{
				"alone":  x.raw[:i] + `"` + other + `"` + rest,
				"before": x.raw[:i] + `"` + other + `":null,"` + key + `"` + rest,
				"twice":  x.raw[:i] + `"` + key + `":null,"` + key + `"` + rest,
			} {
				_, e := x.read(raw)
				want := []string{"." + other + " ", "." + key}
				if kind == "twice" {
					want = []string{"." + key + " 重複欄位"}
				}
				for _, w := range want {
					if e == nil || !strings.Contains(e.Error(), w) {
						t.Errorf("%s %s %s: %v", name, key, kind, e)
					}
				}
			}
		}
		for _, raw := range []string{"", "null", "[]", "{}", x.raw + "{}", strings.Replace(x.raw, `/v1"`, `/v2"`, 1)} {
			if _, e := x.read(raw); e == nil {
				t.Errorf("%s: read %.20s", name, raw)
			}
		}
		if again, e := x.read(strings.Replace(x.raw, `"note"`, `"Remark"`, 1)); e != nil || !reflect.DeepEqual(again, good) {
			t.Error(name, "an extension is no field", e)
		}
	}
}

// A flag of the model sets a value of the same kind as the base has. No reader may
// take another spelling, another type or a null for it.
func TestFlags(t *testing.T) {
	t.Parallel()
	const old = `"flags":{"--sample":{"all":{"sample":"all"}}}`
	for patch, says := range map[string]string{
		`{"inference":{"se_type":"iid","cluster":null}}`:                      "",
		`{"inference":{"se_type":"cluster","cluster":"app"}}`:                 "",
		`{"terms":["x","l"]}`:                                                 "",
		`{"joint":"sample"}`:                                                  "",
		`{"note":{"SE_TYPE":1}}`:                                              "",
		`{"inference":{"SE_TYPE":"iid","cluster":null}}`:                      "$.inference.SE_TYPE ",
		`{"inference":{"se_type":"cluster","cluster":"app","SE_TYPE":"iid"}}`: "$.inference.SE_TYPE ",
		`{"inference":{"SE_TYPE":"iid","se_type":"cluster","cluster":"app"}}`: "$.inference.SE_TYPE ",
		`{"inference":{"se_type":"iid","\u0073e_type":"hc1"}}`:                "$.",
		`{"inference":{"se_type":"iid","Cluster":"app"}}`:                     "$.inference.Cluster ",
		`{"Inference":{"se_type":"iid"}}`:                                     "$.Inference ",
		`{"sample":"all","Sample":"new"}`:                                     "$.Sample ",
		`{"inference":{"se_type":1}}`:                                         "se_type",
		`{"inference":{"se_type":null}}`:                                      "$.inference.se_type ",
		`{"inference":{"se_type":"cluster","cluster":["app"]}}`:               "cluster",
		`{"inference":"iid"}`:                                                 "inference",
		`{"inference":null}`:                                                  "$.inference ",
		`{"terms":"x"}`:                                                       "terms",
		`{"terms":["x",null]}`:                                                "$.terms ",
		`{"sample":true}`:                                                     "sample",
		`{"engine":1}`:                                                        "engine",
		`{"products":{}}`:                                                     "products",
		`{"groupcheck":"main"}`:                                               "",
		`{"groupcheck":null}`:                                                 "$.groupcheck ",
		`{"groupcheck":["main"]}`:                                             "groupcheck",
		`{"joint":["sample"]}`:                                                "joint",
		`null`:                                                                "$ ",
		`[]`:                                                                  "",
	} {
		raw := strings.Replace(modelJSON, old, `"flags":{"--any":{"all":`+patch+`}}`, 1)
		if raw == modelJSON {
			t.Fatal("fixture mismatch")
		}
		d, e := Model([]byte(raw))
		if says == "" && patch != "[]" {
			if e != nil || !json.Valid([]byte(patch)) || len(d.Flags["--any"]["all"]) != 1 {
				t.Errorf("%s: %v", patch, e)
			}
		} else if e == nil || !strings.Contains(e.Error(), says) {
			t.Errorf("%s: %v", patch, e)
		}
	}
}

// Every declaration in this repository can still be read.
func TestExamples(t *testing.T) {
	t.Parallel()
	seen := map[string]int{}
	e := filepath.WalkDir("../..", func(p string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() || filepath.Ext(p) != ".json" {
			return e
		}
		raw, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		// A registered analysis holds the declaration of its model.
		var x struct {
			Schema string          `json:"schema"`
			Decl   json.RawMessage `json:"decl"`
		}
		if json.Unmarshal(raw, &x) != nil {
			return nil
		}
		if len(x.Decl) > 0 {
			raw = x.Decl
			if json.Unmarshal(raw, &x) != nil {
				return nil
			}
		}
		switch x.Schema {
		case "ariadne.audit/v1":
			_, e = Audit(raw)
		case "ariadne.model-decl/v1":
			_, e = Model(raw)
		default:
			return nil
		}
		seen[x.Schema]++
		if e != nil {
			t.Error(p, e)
		}
		return nil
	})
	if e != nil || len(seen) != 2 {
		t.Fatal(seen, e)
	}
	t.Log(seen)
}
