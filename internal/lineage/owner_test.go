package lineage

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A run that cannot be used still says whose it is, if its archive is intact and
// has one declaration.
func TestOwner(t *testing.T) {
	declared := open(t, standard()).Declaration
	change := func(old, new string) func(*example) {
		return func(e *example) {
			if !strings.Contains(e.decl, old) {
				t.Fatal("not in the declaration:", old)
			}
			e.decl = strings.Replace(e.decl, old, new, 1)
		}
	}
	study := `"study":{"id":"` + declared.Study.ID + `"`
	for name, x := range map[string]struct {
		mode  string
		edit  func(*example)
		after func(string) error
		known bool
	}{
		"usable":               {known: true},
		"failed early":         {mode: "early", known: true},
		"failed late":          {mode: "failed", known: true},
		"out of time":          {mode: "timeout", known: true},
		"refused":              {mode: "refused", known: true},
		"a missing output":     {edit: change("outputs/out/sample.csv", "outputs/out/none.csv"), known: true},
		"a missing level":      {edit: func(e *example) { e.omit(t, "sample") }, known: true},
		"another term":         {edit: change(`"schema"`, `"unknown":1,"schema"`), known: true},
		"a similar name":       {edit: change(study, `"Study":{"id":"other"},`+study), known: true},
		"no declaration":       {edit: func(e *example) { e.decl = "" }},
		"two declarations":     {mode: "two"},
		"edited":               {mode: "edited"},
		"another version":      {edit: change("ariadne.lineage/v1", "ariadne.lineage/v2")},
		"not synthetic":        {edit: change(`"synthetic":true`, `"synthetic":false`)},
		"no word on synthetic": {edit: change(`"synthetic":true`, `"synthetic":null`)},
		"two studies":          {edit: change(study, `"study":{"id":"other"},`+study)},
		"not an id":            {edit: change(study, `"study":{"id":"../`+declared.Study.ID+`"`)},
		"no JSON":              {edit: func(e *example) { e.decl += "}" }},
		"changed evidence": {after: func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "evidence/files/data/comments.csv"), nil, 0600)
		}},
		"changed, refused": {mode: "refused", after: func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "evidence/files/base.lineage.json"), nil, 0600)
		}},
		"no receipt": {after: func(dir string) error { return os.Remove(filepath.Join(filepath.Dir(dir), "RECEIPTS.jsonl")) }},
	} {
		t.Run(name, func(t *testing.T) {
			e := standard()
			e.mode = x.mode
			if x.edit != nil {
				x.edit(&e)
			}
			dir := e.run(t)
			if x.after != nil {
				check(t, x.after(dir))
			}
			before := snapshot(t, dir)
			id, synthetic, err := Owner(dir)
			if x.known && (err != nil || id != declared.Study.ID || !synthetic) || !x.known && (id != "" || !errors.Is(err, ErrOwner)) {
				t.Fatal(id, synthetic, err)
			}
			if Open(dir).Eligibility.OK() != (name == "usable") {
				t.Fatal("whether it can be used changed")
			}
			if !reflect.DeepEqual(before, snapshot(t, dir)) {
				t.Fatal("read changed archive")
			}
		})
	}
}
