package impact

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

func digest(c string) string { return strings.Repeat(c, 64) }

const fullSpec = `{"variables":["score"],"units":"share","scale":"linear","direction":"+","groups":["a","b"],"range":[0,1],"title":"合成比较","note":"合成"}`

func figure() Figure {
	return Figure{Data: map[string]string{"plot.csv": digest("a")}, Script: Script{"plot.py", []byte("plot(rows)\n")},
		Spec: json.RawMessage(fullSpec), Style: json.RawMessage(`{"font":"A","width":1}`)}
}

func TestFigures(t *testing.T) {
	spec := func(old, new string) func(*Figure) {
		return func(f *Figure) {
			s := strings.Replace(fullSpec, old, new, 1)
			if s == fullSpec {
				t.Fatal("fixture mismatch", old)
			}
			f.Spec = json.RawMessage(s)
		}
	}
	style := func(s string) func(*Figure) { return func(f *Figure) { f.Style = json.RawMessage(s) } }
	script := func(s string) func(*Figure) { return func(f *Figure) { f.Script.Data = []byte(s) } }
	for name, x := range map[string]struct {
		change func(*Figure)
		want   string
		class  []Class
	}{
		"font":                     {style(`{"font":"B","width":1}`), "cosmetic", nil},
		"every style":              {style(`{"font":"B","size":9,"colour":{"a":"red","b":"blue"},"width":2,"resolution":300,"margin":[1,2],"legend":"top"}`), "cosmetic", nil},
		"no style":                 {style(``), "cosmetic", nil},
		"comment":                  {script("plot(rows) # a\n"), "cosmetic", nil},
		"order of keys":            {style(`{"width":1,"font":"A"}`), "cosmetic", nil},
		"another key":              {style(`{"font":"A","width":1,"bins":3}`), "undecided", nil},
		"key in another case":      {style(`{"Font":"A","width":1}`), "undecided", nil},
		"key twice":                {style(`{"font":"A","font":"B","width":1}`), "undecided", nil},
		"key twice further in":     {style(`{"font":"A","width":1,"colour":{"a":"red","a":"blue"}}`), "undecided", nil},
		"hidden line":              {style(`{"font":"A","width":0}`), "undecided", nil},
		"hidden group":             {style(`{"font":"A","width":1,"colour":{"a":"None"}}`), "undecided", nil},
		"no legend":                {style(`{"font":"A","width":1,"legend":false}`), "undecided", nil},
		"unreadable style":         {style(`{"font":`), "undecided", nil},
		"null style":               {style(`null`), "undecided", nil},
		"huge style":               {style(`{"font":"` + strings.Repeat("a", longestDeclaration) + `"}`), "undecided", nil},
		"variables":                {spec(`"score"`, `"rate"`), "value", nil},
		"units":                    {spec(`"share"`, `"percent"`), "value", nil},
		"scale":                    {spec(`"linear"`, `"log"`), "value", nil},
		"direction":                {spec(`"+"`, `"-"`), "value", nil},
		"groups":                   {spec(`["a","b"]`, `["b","a"]`), "value", nil},
		"range":                    {spec(`[0,1]`, `[0,2]`), "value", nil},
		"title":                    {spec(`合成比较`, `比较`), "undecided", nil},
		"note":                     {spec(`"note":"合成"`, `"note":"合成 "`), "undecided", nil},
		"units and title":          {spec(`"share","scale":"linear","direction":"+","groups":["a","b"],"range":[0,1],"title":"合成比较"`, `"percent","scale":"linear","direction":"+","groups":["a","b"],"range":[0,1],"title":"比较"`), "undecided", []Class{Value}},
		"field left out":           {spec(`"units":"share",`, ``), "undecided", nil},
		"clear colour":             {style(`{"font":"A","width":1,"colour":{"a":"#ff000000"}}`), "undecided", nil},
		"clear short colour":       {style(`{"font":"A","width":1,"colour":{"a":"#f000"}}`), "undecided", nil},
		"nearly clear colour":      {style(`{"font":"A","width":1,"colour":{"a":"#ff000020"}}`), "undecided", nil},
		"solid colour":             {style(`{"font":"A","width":1,"colour":{"a":"#ff0000ff","b":"#00F"}}`), "cosmetic", nil},
		"one solid colour":         {style(`{"font":"A","width":1,"colour":"#f00f"}`), "cosmetic", nil},
		"list of colours":          {style(`{"font":"A","width":1,"colour":["Black","steelblue"]}`), "cosmetic", nil},
		"unknown colour":           {style(`{"font":"A","width":1,"colour":"rgba(255,0,0,0)"}`), "undecided", nil},
		"colour cut short":         {style(`{"font":"A","width":1,"colour":"#ffff0"}`), "undecided", nil},
		"colour as numbers":        {style(`{"font":"A","width":1,"colour":[1,0,0,0]}`), "undecided", nil},
		"colour deeper":            {style(`{"font":"A","width":1,"colour":{"a":{"edge":"red"}}}`), "undecided", nil},
		"pale colour":              {style(`{"font":"A","width":1,"colour":"#ffffff"}`), "undecided", nil},
		"groups in one colour":     {style(`{"font":"A","width":1,"colour":{"a":"red","b":"#F00"}}`), "undecided", nil},
		"place of the legend":      {style(`{"font":"A","width":1,"legend":{"position":"upper left"}}`), "cosmetic", nil},
		"labels of the legend":     {style(`{"font":"A","width":1,"legend":{"position":"top","labels":["b","a"]}}`), "undecided", nil},
		"only labels":              {style(`{"font":"A","width":1,"legend":{"labels":["b","a"]}}`), "undecided", nil},
		"unknown place":            {style(`{"font":"A","width":1,"legend":"b, a"}`), "undecided", nil},
		"legend out of sight":      {style(`{"font":"A","width":1,"legend":{"position":"none"}}`), "undecided", nil},
		"thin line":                {style(`{"font":"A","width":0.001}`), "undecided", nil},
		"tiny text":                {style(`{"font":"A","width":1,"size":0.5}`), "undecided", nil},
		"size of the page":         {style(`{"font":"A","width":1,"size":[6,4]}`), "cosmetic", nil},
		"size with a unit":         {style(`{"font":"A","width":1,"size":"9pt"}`), "undecided", nil},
		"size of parts":            {style(`{"font":"A","width":1,"size":{"title":9}}`), "undecided", nil},
		"few points":               {style(`{"font":"A","width":1,"resolution":5}`), "undecided", nil},
		"no margin":                {style(`{"font":"A","width":1,"margin":[1,-1]}`), "undecided", nil},
		"margin of parts":          {style(`{"font":"A","width":1,"margin":{"left":1}}`), "undecided", nil},
		"font of signs":            {style(`{"font":"Wingdings","width":1}`), "undecided", nil},
		"font of parts":            {style(`{"font":{"family":"B"},"width":1}`), "undecided", nil},
		"script without text":      {func(f *Figure) { f.Script.Data = nil }, "undecided", nil},
		"data without path":        {func(f *Figure) { f.Data = map[string]string{" ": digest("a")} }, "undecided", nil},
		"unknown field":            {spec(`"note"`, `"extra":1,"note"`), "undecided", nil},
		"unknown field last":       {spec(`"note":"合成"`, `"note":"合成","extra":1`), "undecided", nil},
		"field twice":              {spec(`"units":"share"`, `"units":"share","units":"share"`), "undecided", nil},
		"no spec":                  {func(f *Figure) { f.Spec = nil }, "undecided", nil},
		"null spec":                {func(f *Figure) { f.Spec = json.RawMessage(`null`) }, "undecided", nil},
		"group left out":           {script("plot(rows[rows.group!='a'])\n"), "undecided", nil},
		"choice in the script":     {script("keep = 1\nplot(rows)\n"), "undecided", nil},
		"data":                     {func(f *Figure) { f.Data = map[string]string{"plot.csv": digest("b")} }, "undecided", nil},
		"more data":                {func(f *Figure) { f.Data = map[string]string{"plot.csv": digest("a"), "b.csv": digest("b")} }, "undecided", nil},
		"no data":                  {func(f *Figure) { f.Data = nil }, "undecided", nil},
		"data without digest":      {func(f *Figure) { f.Data = map[string]string{"plot.csv": ""} }, "undecided", nil},
		"colour of another group":  {style(`{"font":"A","width":1,"colour":{"a":"red","bb":"blue"}}`), "undecided", nil},
		"colour of one group":      {style(`{"font":"A","width":1,"colour":{"a":"red"}}`), "undecided", nil},
		"colour of more groups":    {style(`{"font":"A","width":1,"colour":{"a":"red","b":"blue","c":"black"}}`), "undecided", nil},
		"colour of a longer name":  {style(`{"font":"A","width":1,"colour":{"a":"red","B":"blue"}}`), "undecided", nil},
		"colour that differs in R": {style(`{"font":"A","width":1,"colour":["purple","#A020F0"]}`), "undecided", nil},
		"another one in R":         {style(`{"font":"A","width":1,"colour":["maroon","#B03060"]}`), "undecided", nil},
		"half clear colour":        {style(`{"font":"A","width":1,"colour":"#00000080"}`), "undecided", nil},
		"clear over another":       {style(`{"font":"A","width":1,"colour":{"a":"#00000080","b":"#7f7f7f"}}`), "undecided", nil},
		"colour not quite solid":   {style(`{"font":"A","width":1,"colour":"#ff0000fe"}`), "undecided", nil},
		"fewer colours":            {style(`{"font":"A","width":1,"colour":["red"]}`), "undecided", nil},
		"more colours than groups": {style(`{"font":"A","width":1,"colour":["red","blue","black"]}`), "cosmetic", nil},
		"font without a name":      {style(`{"font":"\ufe0f","width":1}`), "undecided", nil},
		"unseen path":              {func(f *Figure) { f.Data = map[string]string{"\u034f\ufe00": digest("a")} }, "undecided", nil},
		"unseen path of one sign":  {func(f *Figure) { f.Data = map[string]string{"\u115f": digest("a")} }, "undecided", nil},
	} {
		t.Run(name, func(t *testing.T) {
			old, new := figure(), figure()
			x.change(&new)
			for _, side := range [][2]Figure{{old, new}, {new, old}} {
				v := CompareFigures(side[0], side[1])
				if answer(v) != x.want || x.class != nil && !slices.Equal(v.Classes, x.class) {
					t.Errorf("%+v", v)
				}
			}
		})
	}
	// What is unknown on both sides is not the same.
	for name, change := range map[string]func(*Figure){
		"no spec":       func(f *Figure) { f.Spec = nil },
		"field missing": spec(`"units":"share",`, ``),
		"no data":       func(f *Figure) { f.Data = nil },
		"unknown style": style(`{"bins":3}`),
		"no digest":     func(f *Figure) { f.Data = map[string]string{"plot.csv": "x"} },
		"no path":       func(f *Figure) { f.Data = map[string]string{"": digest("a")} },
		"blank path":    func(f *Figure) { f.Data = map[string]string{" ": digest("a")} },
		"no script":     func(f *Figure) { f.Script = Script{} },
		"no content":    func(f *Figure) { f.Script.Data = nil },
		"unknown value": style(`{"legend":{"labels":["a"]}}`),
		"unknown group": style(`{"colour":{"a":"red","bb":"blue"}}`),
		"unseen path":   func(f *Figure) { f.Data = map[string]string{"\u034f\ufe00": digest("a")} },
	} {
		f := figure()
		change(&f)
		if v := CompareFigures(f, f); answer(v) != "undecided" {
			t.Errorf("%s: %+v", name, v)
		}
		if next := f; !strings.HasPrefix(name, "unknown") {
			next.Style = json.RawMessage(`{"font":"B","width":1}`)
			if v := CompareFigures(f, next); answer(v) != "undecided" || !slices.ContainsFunc(v.Basis, func(b Basis) bool { return b.Rule == "missing" || b.Rule == "unreadable" }) {
				t.Errorf("%s, another font: %+v", name, v)
			}
		}
	}
	// A colour for each group needs groups that are declared, and the same signs everywhere.
	for groups, want := range map[string]string{`["a","b"]`: "cosmetic", `["b","a"]`: "cosmetic", `null`: "undecided", `[]`: "undecided", `"a, b"`: "undecided", `["a","b","b"]`: "undecided", `["a","b",null]`: "undecided", `["a","b","\ufe0f"]`: "undecided"} {
		old := figure()
		spec(`["a","b"]`, groups+` `)(&old)
		old.Script = Script{"plot.R", []byte("plot(rows)\n")}
		new := old
		new.Style = json.RawMessage(`{"font":"A","width":1,"colour":{"a":"red","b":"blue"}}`)
		for _, side := range [][2]Figure{{old, new}, {new, old}} {
			if v := CompareFigures(side[0], side[1]); answer(v) != want {
				t.Errorf("groups %s: %+v", groups, v)
			}
		}
	}
	// A list has to have a colour for each group, and one colour is for all of them.
	for groups, want := range map[string][2]string{`["a","b"]`: {"cosmetic", "cosmetic"}, `["a"]`: {"cosmetic", "cosmetic"}, `["a","b","c"]`: {"undecided", "cosmetic"}, `null`: {"undecided", "cosmetic"}, `[]`: {"undecided", "cosmetic"},
		`"a, b"`: {"undecided", "cosmetic"}, `["a","a"]`: {"undecided", "cosmetic"}, `["a",null]`: {"undecided", "cosmetic"}, `["a"," "]`: {"undecided", "cosmetic"}} {
		old := figure()
		old.Spec = json.RawMessage(strings.Replace(fullSpec, `["a","b"]`, groups, 1))
		for i, colour := range []string{`["red","blue"]`, `"red"`} {
			new := old
			new.Style = json.RawMessage(`{"font":"A","width":1,"colour":` + colour + `}`)
			for _, side := range [][2]Figure{{old, new}, {new, old}} {
				if v := CompareFigures(side[0], side[1]); answer(v) != want[i] {
					t.Errorf("groups %s, %s: %+v", groups, colour, v)
				}
			}
		}
	}
	// A list that stays as it is leaves out no more than before.
	same, next := figure(), figure()
	same.Style, next.Style = json.RawMessage(`{"font":"A","colour":["red"]}`), json.RawMessage(`{"font":"B","colour":["red"]}`)
	if v := CompareFigures(same, next); !v.Cosmetic() {
		t.Errorf("%+v", v)
	}
	// A group that is null is not one with an empty name.
	old, new := figure(), figure()
	spec(`["a","b"]`, `["a",null]`)(&old)
	spec(`["a","b"]`, `["a",null]`)(&new)
	new.Style = json.RawMessage(`{"font":"A","width":1,"colour":{"a":"red","":"blue"}}`)
	if v := CompareFigures(old, new); answer(v) != "undecided" {
		t.Errorf("%+v", v)
	}
	// What stays as it is hides nothing more than before.
	old, new = figure(), figure()
	old.Style = json.RawMessage(`{"font":"A","legend":false,"colour":"#ff000040"}`)
	new.Style = json.RawMessage(`{"font":"B","legend":false,"colour":"#ff000040"}`)
	if v := CompareFigures(old, new); !v.Cosmetic() {
		t.Errorf("%+v", v)
	}
}

func TestExampleFigures(t *testing.T) {
	var x struct {
		Figure struct {
			Data   struct{ Path, SHA256 string }
			Spec   map[string]any
			Script string
			Style  json.RawMessage
		}
		Edits    map[string]map[string]any
		Citation [2][3]any
	}
	var want struct {
		Figures map[string]string
		Page    string
	}
	example(t, "changes.json", &x)
	example(t, "expected.json", &want)
	if len(x.Edits) == 0 || len(x.Edits) != len(want.Figures) {
		t.Fatal("fixture mismatch")
	}
	encode := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for name, change := range x.Edits {
		old := Figure{Data: map[string]string{x.Figure.Data.Path: x.Figure.Data.SHA256}, Script: Script{"plot.py", []byte(x.Figure.Script)}, Spec: encode(x.Figure.Spec), Style: x.Figure.Style}
		new, spec := old, maps.Clone(x.Figure.Spec)
		for k, v := range change {
			switch k {
			case "font":
				new.Style = encode(change)
			case "script":
				new.Script.Data = []byte(v.(string))
			default:
				spec[k] = v
			}
		}
		new.Spec = encode(spec)
		if got := answer(CompareFigures(old, new)); got != want.Figures[name] {
			t.Errorf("%s: %s, want %s", name, got, want.Figures[name])
		}
	}
	cite := func(c [3]any) Citation {
		return Citation{Work: c[0].(string), Content: digest("a"), Passage: sha(c[1].(string)), Page: string(encode(c[2]))}
	}
	if got := answer(CompareCitations(cite(x.Citation[0]), cite(x.Citation[1]))); got != want.Page {
		t.Error("page", got)
	}
}

func TestCitations(t *testing.T) {
	old := Citation{"work", digest("a"), digest("b"), "1"}
	for name, x := range map[string]struct {
		new  Citation
		want string
	}{
		"page":              {Citation{"work", digest("a"), digest("b"), "2"}, "cosmetic"},
		"nothing":           {old, "cosmetic"},
		"page and passage":  {Citation{"work", digest("a"), digest("c"), "2"}, "value"},
		"page and edition":  {Citation{"work", digest("c"), digest("b"), "2"}, "value"},
		"page and work":     {Citation{"other", digest("a"), digest("b"), "2"}, "value"},
		"no passage":        {Citation{"work", digest("a"), "", "2"}, "undecided"},
		"no content":        {Citation{"work", "", digest("b"), "2"}, "undecided"},
		"no work":           {Citation{"", digest("a"), digest("b"), "2"}, "undecided"},
		"digest cut short":  {Citation{"work", digest("a"), "bb", "2"}, "undecided"},
		"passage with text": {Citation{"work", digest("a"), sha(""), "2"}, "undecided"},
	} {
		for _, side := range [][2]Citation{{old, x.new}, {x.new, old}} {
			if v := CompareCitations(side[0], side[1]); answer(v) != x.want {
				t.Errorf("%s: %+v", name, v)
			}
		}
	}
	// Two passages or works without a text are not known to be the same.
	for _, c := range []Citation{{"work", digest("a"), sha(""), "1"}, {"work", sha(""), digest("b"), "1"}, {" \t", digest("a"), digest("b"), "1"}, {"\u200b\u3000", digest("a"), digest("b"), "1"},
		{"\u034f\ufe00", digest("a"), digest("b"), "1"}, {"\u115f", digest("a"), digest("b"), "1"}, {"\ufe0f", digest("a"), digest("b"), "1"}} {
		next := c
		next.Page = "2"
		if v := CompareCitations(c, next); answer(v) != "undecided" {
			t.Errorf("%+v", v)
		}
	}
}

// A text that can be seen stays one whatever is in it.
func TestBlank(t *testing.T) {
	for s, want := range map[string]bool{"": true, " \t\n": true, "\u034f\ufe00": true, "\u115f": true, "\ufe0f": true, "\U000e0100": true, "\u2800\u3164": true, "\u200d\u00a0": true,
		"a": false, "a\ufe0f": false, "\u034f甲": false, "\u2764\ufe0f": false, "-": false} {
		if blank(s) != want {
			t.Errorf("%+q", s)
		}
	}
}

type versions map[int]map[string]string

func (v versions) Components(r refs.Ref) (map[string]string, error) {
	x, ok := v[r.Version]
	if !ok {
		return nil, os.ErrNotExist
	}
	return x, nil
}

func TestMeasurements(t *testing.T) {
	base := map[string]string{}
	for name := range components {
		base[name] = digest("a")
	}
	ref := func(n int) refs.Ref {
		return refs.Ref{Study: refs.Study{ID: "s", Synthetic: true}, Kind: "measurement", ID: "m", Version: n, SHA256: digest("a")}
	}
	compare := func(change map[string]string) Verdict {
		t.Helper()
		next := maps.Clone(base)
		for k, v := range change {
			if next[k] = v; v == "" {
				delete(next, k)
			}
		}
		v, err := CompareMeasurements(versions{1: base, 2: next}, ref(1), ref(2))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for name, want := range map[string]string{
		"dataset": "sample", "definition": "definition", "coding": "value", "identity": "sample", "window": "sample", "denominator": "sample",
		"undetermined_policy": "sample", "score.direction": "value", "score.weights": "value", "score.aggregate": "value", "score.missing": "sample",
	} {
		v := compare(map[string]string{name: digest("b")})
		if answer(v) != want || len(v.Basis) != 1 || v.Basis[0].Part != name {
			t.Errorf("%s: %+v", name, v)
		}
		if v = compare(map[string]string{name: ""}); answer(v) != "undecided" {
			t.Errorf("%s left out: %+v", name, v)
		}
	}
	if v := compare(map[string]string{"definition": digest("b"), "coding": digest("b")}); answer(v) != "definition+value" || len(v.Basis) != 2 {
		t.Errorf("%+v", v)
	}
	// What cannot be read does not hide the rest, and is named.
	if v := compare(map[string]string{"definition": "", "coding": digest("b")}); answer(v) != "undecided" || !slices.Equal(v.Classes, []Class{Value}) ||
		!slices.ContainsFunc(v.Basis, func(b Basis) bool { return b.Part == "definition" && b.Rule == "missing" }) {
		t.Errorf("unread component: %+v", v)
	}
	if v := compare(nil); answer(v) != "undecided" || len(v.Basis) != 1 {
		t.Errorf("same components: %+v", v)
	}
	if v := compare(map[string]string{"new": digest("b"), "coding": digest("b")}); answer(v) != "undecided" || !reflect.DeepEqual(v.Classes, []Class{Value}) {
		t.Errorf("unknown component: %+v", v)
	}
	// A component that is not there is not an empty one.
	for name, x := range map[string]struct {
		old, new, rule string // - for a component that is not there
	}{
		"comes empty":   {"-", "", "component"},
		"comes":         {"-", digest("a"), "component"},
		"changes":       {digest("a"), digest("b"), "component"},
		"empty on both": {"", "", "missing"},
		"no digest":     {"x", "x", "missing"},
		"of nothing":    {sha(""), sha(""), "missing"},
		"stays":         {digest("a"), digest("a"), ""},
		"on no side":    {"-", "-", ""},
	} {
		sides := versions{1: maps.Clone(base), 2: maps.Clone(base)}
		sides[2]["coding"] = digest("b")
		for i, s := range []string{x.old, x.new} {
			if s != "-" {
				sides[i+1]["extra"] = s
			}
		}
		for _, r := range [][2]int{{1, 2}, {2, 1}} {
			v, err := CompareMeasurements(sides, ref(r[0]), ref(r[1]))
			rule := ""
			for _, b := range v.Basis {
				if b.Part == "extra" {
					rule = b.Rule
				}
			}
			if err != nil || (v.State == Undecided) != (x.rule != "") || rule != x.rule || !slices.Equal(v.Classes, []Class{Value}) {
				t.Errorf("%s: %+v %v", name, v, err)
			}
		}
	}
	if _, err := CompareMeasurements(versions{1: base}, ref(1), ref(2)); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	other := ref(1)
	other.Study.Synthetic = false
	if _, err := CompareMeasurements(versions{1: base}, ref(1), other); !errors.Is(err, refs.ErrStudy) {
		t.Error(err)
	}
}

func TestFields(t *testing.T) {
	for want, list := range map[string][]string{
		"model": {"--spec", "argv.--vcov", "expected.inference", "--engine", "expected.terms", "argv.--joint", "engine", "inference"}, "sample": {"--sample", "--products", "expected.sample"},
		"undecided": {"expected", "expected.joint", "expected.outcome", "steps[0].workdir", "input.data.csv.sha256", "script.a.py.sha256", "--other", "", "Terms",
			"argv.expected.sample", "argv.sample", "expected.--sample", "argv.argv.--sample", "expected.expected.sample", "sample", "expected."},
	} {
		for _, f := range list {
			if v := CompareFields([]string{f}); answer(v) != want {
				t.Errorf("%s: %+v", f, v)
			}
		}
	}
	if v := CompareFields([]string{"--sample", "--spec", "--spec"}); answer(v) != "model+sample" || len(v.Basis) != 2 {
		t.Errorf("%+v", v)
	}
	if v := CompareFields([]string{"--sample", "expected.joint"}); answer(v) != "undecided" || !reflect.DeepEqual(v.Classes, []Class{Sample}) {
		t.Errorf("%+v", v)
	}
	if v := CompareFields([]string{"--sample", "target"}); answer(v) != "undecided" || !reflect.DeepEqual(v.Classes, []Class{Sample}) {
		t.Errorf("%+v", v)
	}
	if v := CompareFields([]string{"--spec", "argv.expected.sample"}); answer(v) != "undecided" || !reflect.DeepEqual(v.Classes, []Class{Model}) {
		t.Errorf("%+v", v)
	}
	if v := CompareFields(nil); answer(v) != "undecided" || len(v.Basis) != 1 {
		t.Errorf("%+v", v)
	}
}

// A setting or flag that is new has to be placed in the table, or named here as one
// that no comparison gives.
func TestSettings(t *testing.T) {
	fields := []string{}
	for f := range reflect.TypeFor[studydecl.Settings]().Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		fields = append(fields, "expected."+name)
		if _, known := settings["expected."+name]; known == slices.Contains([]string{"outcome", "fixed_effects", "weights"}, name) {
			t.Error(name, known)
		}
	}
	for name := range settings {
		if strings.HasPrefix(name, "expected.") && !slices.Contains(fields, name) {
			t.Error("no such setting", name)
		}
		if flag := strings.TrimPrefix(name, "argv."); strings.HasPrefix(flag, "--") && estmodel.Field(flag) == "" {
			t.Error("no such flag", name)
		}
	}
}

// Whatever wrote it, an open verdict never lets a product stay as it is.
func TestOpenVerdict(t *testing.T) {
	v := Verdict{State: Decided, Classes: []Class{Cosmetic}}
	if !v.Cosmetic() {
		t.Error(v)
	}
	for _, v := range []Verdict{{}, {State: Undecided, Classes: v.Classes}, {State: Decided}, {State: Decided, Classes: []Class{Cosmetic, Value}}} {
		if v.Cosmetic() {
			t.Error(v)
		}
	}
}

// A verdict keeps its form in the records of a change.
func TestJSON(t *testing.T) {
	for want, v := range map[string]Verdict{
		`{"state":"decided","classes":["cosmetic"],"basis":[{"part":"case.R","rule":"tokens","reason":"去掉注释和空白后，代码完全相同"}]}`: between("case.R", "x # a\n", "x # b\n"),
		`{"state":"undecided","classes":[],"basis":[{"part":"citation","rule":"missing","reason":"没有写明引用哪篇文献"}]}`:           CompareCitations(Citation{}, Citation{}),
	} {
		if b, err := json.Marshal(v); err != nil || string(b) != want {
			t.Errorf("%s %v", b, err)
		}
	}
}
