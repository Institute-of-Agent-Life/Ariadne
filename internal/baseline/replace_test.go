package baseline

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// derive turns the synthetic manifest into one that replaces its input.
func (f *fixture) derive() {
	f.m.Reference = Reference{Kind: "none"}
	f.m.Derivation = &Derivation{Mode: "run", Changes: []LeverChange{{Lever: "inputs", Old: "a", New: "b"}},
		Replace: []Replacement{{Path: f.m.Files[1].Path, Role: f.m.Files[1].Role, OldSHA256: sum("previous"), SHA256: f.m.Files[1].SHA256}}}
}

func TestReplacement(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Manifest)
		says   string
	}{
		"as registered":    {func(*Manifest) {}, ""},
		"no replacement":   {func(m *Manifest) { m.Derivation.Replace, m.Derivation.Changes = nil, []LeverChange{} }, ""},
		"unlisted":         {func(m *Manifest) { m.Derivation.Replace[0].Path = "data/other.csv" }, "files differ"},
		"other spelling":   {func(m *Manifest) { m.Derivation.Replace[0].Path = "./" + m.Files[1].Path }, "files differ"},
		"other content":    {func(m *Manifest) { m.Derivation.Replace[0].SHA256 = sum("x") }, "files differ"},
		"other role":       {func(m *Manifest) { m.Derivation.Replace[0].Role = "script" }, "files differ"},
		"no old digest":    {func(m *Manifest) { m.Derivation.Replace[0].OldSHA256 = "" }, "replace[0]"},
		"control file":     {func(m *Manifest) { m.Files[1].Role, m.Derivation.Replace[0].Role = "support", "support" }, "replace[0]"},
		"twice":            {func(m *Manifest) { m.Derivation.Replace = append(m.Derivation.Replace, m.Derivation.Replace[0]) }, "order"},
		"not declared":     {func(m *Manifest) { m.Derivation.Replace = nil }, "changes do not match"},
		"as another lever": {func(m *Manifest) { m.Derivation.Changes[0].Lever = "dedupe" }, "changes do not match"},
		"with a lever": {func(m *Manifest) {
			m.Derivation.Changes = append(m.Derivation.Changes, LeverChange{Lever: "dedupe"})
		}, "changes do not match"},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.derive()
			tc.change(&f.m)
			f.save()
			digest, e := Digest(f.manifest)
			if tc.says != "" {
				if e == nil || !strings.Contains(e.Error(), tc.says) {
					t.Fatal(e)
				}
				return
			}
			must(t, e)
			f.m.Confirmation = &Confirmation{"tester", digest}
			f.save()
			line, _, e := RunDerived(f.manifest, f.runs, func(x *Derivation, _ string) error {
				if !reflect.DeepEqual(x, f.m.Derivation) {
					t.Errorf("%+v", x)
				}
				return nil
			})
			must(t, e)
			v, e := OpenVerified(filepath.Join(f.runs, strings.Fields(line)[1]))
			must(t, e)
			defer v.Close()
			if !reflect.DeepEqual(v.Record.Derivation.Replace, f.m.Derivation.Replace) {
				t.Fatalf("%+v", v.Record.Derivation)
			}
		})
	}
}
