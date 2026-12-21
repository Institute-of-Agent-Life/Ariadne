package branch

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func TestEqualsRestore(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
				res, err := f.Run(f.authorize(t, p))
				must(t, err)
				checkMismatch(t, f, res, "c00001")
				checkCount(t, f, res, 577)
				archived, err := baseline.OpenVerified(filepath.Join(f.runs, res.Run))
				must(t, err)
				formal, err := archived.Evidence("outputs/out/membership.csv")
				archived.Close()
				must(t, err)
				preview := read(t, filepath.Join(f.work, previewPath(p.ID, 1), "out/membership.csv"))
				if !bytes.Contains(formal, []byte("a\r\nb")) || !bytes.Contains(preview, []byte("a\nb")) {
					t.Fatal("lost CRLF difference")
				}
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

func addArgs(t *testing.T, src string, args ...string) {
	t.Helper()
	p := filepath.Join(src, "t01", "base.manifest.json")
	var m map[string]any
	must(t, json.Unmarshal(read(t, p), &m))
	pipeline := m["steps"].([]any)[0].(map[string]any)["pipeline"].([]any)
	for _, arg := range args {
		pipeline[0] = append(pipeline[0].([]any), arg)
	}
	save(t, p, m)
}

func TestAbbreviatedLever(t *testing.T) {
	t.Parallel()
	for arg, flag := range map[string]string{"--excl=08": "--exclude-product", "--restore-r=c00650": "--restore-record"} {
		t.Run(arg, func(t *testing.T) {
			f := setup(t, "t01", "base", func(src string) { addArgs(t, src, arg) })
			_, err := f.Propose(input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
			if err == nil || !strings.Contains(err.Error(), arg) || !strings.Contains(err.Error(), flag) {
				t.Errorf("expected rejection naming %s and %s, got %v", arg, flag, err)
			}
			for _, dir := range []string{"proposals", "authorizations"} {
				got, e := list(f.Dispatcher.work, dir)
				must(t, e)
				if len(got) > 0 {
					t.Errorf("unexpected %s: %v", dir, got)
				}
			}
		})
	}
}
