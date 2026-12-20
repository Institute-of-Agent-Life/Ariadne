package branch

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func TestEqualsRestore(t *testing.T) {
	f := setup(t, "t01", "restore-one", func(src string) {
		file := filepath.Join(src, "t01", "restore-one.manifest.json")
		raw := read(t, file)
		after := bytes.Replace(raw, []byte("\"--restore\",\n          \""+focus+"\""), []byte("\"--restore="+focus+"\""), 1)
		if bytes.Equal(raw, after) {
			t.Fatal("fixture mismatch")
		}
		must(t, os.WriteFile(file, after, 0600))
	})
	b, e := f.Dispatcher.base(f.base)
	must(t, e)
	if !slices.Equal(b.sets["restore"], []string{focus}) || len(b.expected()) != 47 || slices.Contains(b.expected(), focus) {
		t.Errorf("base=%v sweep=%d", b.sets["restore"], len(b.expected()))
	}
	u, e := lineage.Open(filepath.Join(f.runs, f.base)).Unit("01-2025-05")
	must(t, e)
	in := input(f.base, "group", f.selection(t, u.Members[0].Key), Change{Lever: "restore", Add: []string{u.Unit}})
	if _, e = f.Propose(in); e == nil {
		t.Error("accepted empty Base")
	}
	in.Changes[0].Base = []string{focus}
	res := f.execute(t, f.authorize(t, f.propose(t, in)), 613)
	v, e := baseline.OpenVerified(filepath.Join(f.runs, res.Run))
	must(t, e)
	defer v.Close()
	argv := v.Manifest.Steps[0].Pipeline[0]
	if !slices.Equal(argv[3:], []string{"--restore", u.Unit, "--restore", focus}) {
		t.Fatal(argv)
	}
}

func TestCSVFidelity(t *testing.T) {
	for _, mode := range []string{"preview", "formal"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t, "t01", "base", func(src string) {
				condition := "args.preview"
				if mode == "formal" {
					condition = "not args.preview"
				}
				patch(t, src, "scripts/clean.py", `    write("out/membership.csv", header, members)`, `    members[0][4] = "a\r\nb" if restored and `+condition+` else "a\nb"
    write("out/membership.csv", header, members)`)
			})
			p := f.propose(t, input(f.base, "record", f.selection(t, "c00650"), Change{Lever: "restore_record", Add: []string{"c00650"}}))
			if mode == "preview" {
				v, e := f.Preview(p.ID)
				must(t, e)
				if v.Status != "succeeded" || v.InScope || !slices.Contains(v.Outside, "c00001") {
					t.Fatalf("reason drift: in_scope=%t outside=%v", v.InScope, v.Outside)
				}
				_, e = f.Authorize("tester", "", []Item{{Proposal: p.ID, Version: v.Version}}, 1)
				denied(t, e)
			} else {
				res := f.execute(t, f.authorize(t, p), 577)
				if _, e := f.Adopt(p.ID, res.Run, "tester"); e == nil {
					t.Fatal("adopted CRLF drift")
				}
			}
		})
	}
	t.Run("emptyKey", func(t *testing.T) {
		for _, data := range []string{"unit\nA\n\nB\n", "unit\r\nA\r\n\r\nB\r\n", "unit\nA\r"} {
			if rows, e := parseCSV([]byte(data), "unit"); e == nil {
				t.Errorf("accepted %q as %d rows", data, len(rows))
			}
		}
	})
}
