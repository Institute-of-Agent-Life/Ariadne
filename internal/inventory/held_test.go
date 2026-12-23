package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// The place of the store is looked at once more when all is read, just before the
// journal writes.
func TestStoreMovedMeanwhile(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"register", "import"} {
		for _, moved := range []bool{false, true} {
			outer := t.TempDir()
			write(t, outer, map[string]string{"s/x": "", "data/t.csv": "term,estimate,se\nx,1.5,0.5\n"})
			l := labAt(t, outer+"/s")
			var before map[string][3]any
			l.pause = func(at string) {
				if at == "prepared" && moved {
					must(t, os.Rename(outer+"/s", outer+"/data/s"))
					before = all(t, outer)
				}
			}
			err := l.entrances()[name](outer+"/data", "a")
			if !moved {
				must(t, err)
				continue
			}
			is(t, err, ErrStore)
			equal(t, all(t, outer), before)
		}
	}
}

// Who is told that there is a newer version gets its content only if it may be
// read now.
func TestNewerVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const secret = "a_name_that_is_revoked"
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	dir := write(t, t.TempDir(), map[string]string{secret + ".csv": "term,estimate,se\nx,1.5,0.5\n", secret + ".py": "x"})
	other := write(t, t.TempDir(), map[string]string{"t.csv": "term,estimate,se\nx,1.5,0.5\n", "s.py": "x"})
	count := 0
	head := func() Head { count++; return Head{RequestID: "h" + strconv.Itoa(count), ID: "one"} }
	for kind, put := range map[string]func(dir, name string) (refs.Object, error){
		"inventory": func(d, _ string) (refs.Object, error) {
			return l.Register(ctx, study, me, Registration{Head: head()}, d)
		},
		"oldtable": func(d, name string) (refs.Object, error) {
			return l.Import(ctx, study, me, Import{Head: head(), File: name + ".csv", Focal: "x"}, d)
		},
		"script_map": func(d, name string) (refs.Object, error) {
			return l.MapScripts(ctx, study, me, ScriptMapping{RequestID: head().RequestID, Entries: []MappingEntry{{run, "estimate.py", name + ".py"}}}, d)
		},
	} {
		l.refuse = nil
		first, err := put(dir, secret)
		must(t, err)
		for _, revoked := range []bool{false, true} {
			if revoked {
				l.refuse = func(_ string, targets []Target) error {
					if slices.ContainsFunc(targets, func(x Target) bool { return strings.HasPrefix(x.Path, secret) }) {
						return errRevoked
					}
					return nil
				}
			}
			o, err := put(other, map[string]string{"inventory": "", "oldtable": "t", "script_map": "s"}[kind])
			var stale *refs.Stale
			if !errors.As(err, &stale) || o.Content != nil {
				t.Fatal(kind, err)
			}
			if got := stale.Latest.Ref; got.Version != 1 || got.ID != first.Ref.ID || got.Kind != kind {
				t.Error(kind, got)
			}
			if !revoked {
				if !bytes.Equal(stale.Latest.Content, first.Content) {
					t.Error(kind, "the content is held back without a reason")
				}
				continue
			}
			for e := err; e != nil; e = errors.Unwrap(e) {
				raw, _ := json.Marshal(e)
				if strings.Contains(string(raw)+e.Error(), secret) || strings.Contains(string(raw), `"entries"`) {
					t.Error(kind, string(raw))
				}
			}
		}
	}
}

// A confirmation without any number says something about the run as well.
func TestMatchWithoutNumbers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, stage := range []string{"", "prepared", "confirm", "after"} {
		for _, how := range []string{"trust", "access"} {
			l := fresh(t)
			run, _ := withRuns(t, l, false)
			dir := write(t, t.TempDir(), map[string]string{"t.csv": "term,estimate_A,se_A,n_A\nxw,?,?,?\n"})
			revoke := func(at string) {
				if at != stage || at == "" {
					return
				}
				if how == "trust" {
					l.distrust[run.ID] = true
					return
				}
				l.refuse = func(_ string, targets []Target) error {
					if slices.ContainsFunc(targets, func(x Target) bool { return x.Run == run.ID }) {
						return errRevoked
					}
					return nil
				}
			}
			in := Import{Head: Head{RequestID: "i"}, File: "t.csv", Focal: "xw", Outcome: "another"}
			o, x := l.imported(t, in, dir)
			if len(x.Candidates) != 0 {
				t.Fatal(x.Candidates)
			}
			r := MatchRequest{Head: Head{RequestID: "m", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}
			p, err := l.Preview(ctx, study, r, dir)
			must(t, err)
			if p.Status != Contradicted || len(p.Checks) != 0 {
				t.Fatal(p)
			}
			r.PreviewSHA256 = p.SHA256
			l.pause = revoke
			_, err = l.Confirm(ctx, study, me, r, dir)
			l.pause = nil
			if stage == "prepared" || stage == "confirm" {
				if !errors.Is(err, errRevoked) {
					t.Error(stage, how, err)
				}
				if _, _, err = l.stored(study, o.Ref.ID, 2); !errors.Is(err, refs.ErrNotFound) {
					t.Error(stage, how, "published", err)
				}
				continue
			}
			must(t, err)
			revoke("after")
			again, err := l.Confirm(ctx, study, me, r, dir)
			if (stage == "after") != errors.Is(err, errRevoked) || stage == "" && err != nil || err != nil && again.Content != nil {
				t.Error(stage, how, err)
			}
			if stage == "" {
				continue
			}
			// The next version holds nothing of the run, and can be asked for again.
			in.Head = Head{RequestID: "i2", ID: o.Ref.ID, BaseVersion: 2}
			for range 2 {
				o, x := l.imported(t, in, dir)
				if c := x.Columns[0]; c.Status != Candidate || !slices.Equal(c.Reasons, []string{"run_untrusted"}) || o.Ref.Version != 3 {
					t.Error(stage, how, c.Status, c.Reasons)
				}
			}
			// When it may be used again and is judged again, it counts again.
			l.refuse, l.distrust[run.ID] = nil, false
			in.Head = Head{RequestID: "i3", ID: o.Ref.ID, BaseVersion: 3}
			_, x = l.imported(t, in, dir)
			if c := x.Columns[0]; c.Status != Contradicted {
				t.Error(stage, how, c.Status, c.Reasons)
			}
			stage = "after"
			revoke("after")
			if _, err = l.Import(ctx, study, me, in, dir); !errors.Is(err, errRevoked) {
				t.Error(stage, how, "the verdict is given out again", err)
			}
		}
	}
}

// What the researcher said of a file goes before a name that is the same.
func TestMappedToItsOwnName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	script, err := os.ReadFile(samples + "models/base/estimate.py")
	must(t, err)
	l := fresh(t)
	run, _ := withRuns(t, l, false)
	dir := l.project(t)
	write(t, dir, map[string]string{"estimate.py": string(script)})
	o, _ := l.imported(t, sampleColumns(t)["confirmed"].request(), dir)
	look := func() (Status, []string) {
		t.Helper()
		p, err := l.Preview(ctx, study, MatchRequest{Head: Head{RequestID: "p", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: run}, dir)
		must(t, err)
		return p.Status, p.Reasons
	}
	if status, reasons := look(); status != Reproduced {
		t.Fatal(status, reasons)
	}
	version := 0
	link := func(to string) {
		t.Helper()
		_, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: "m" + strconv.Itoa(version), BaseVersion: version, Entries: []MappingEntry{{run, "estimate.py", to}}}, dir)
		must(t, err)
		version++
	}
	link("estimate.py")
	if status, reasons := look(); status != Reproduced {
		t.Fatal(status, reasons)
	}
	write(t, dir, map[string]string{"estimate.py": "changed"})
	if status, reasons := look(); status != NumericMatch || !slices.Equal(reasons, []string{"script"}) {
		t.Error("the file is another one by now", status, reasons)
	}
	link("")
	if status, reasons := look(); status != Reproduced {
		t.Error("nothing is said of the file any more", status, reasons)
	}
	link("estimate.py") // which is not what the run used
	if status, _ := look(); status != NumericMatch {
		t.Error("the file never was the script", status)
	}
}

// An entry of the script map is used only while its own file and its own run may
// be, whatever became of the file since then.
func TestEntryMayBeUsed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	script, err := os.ReadFile(samples + "models/base/estimate.py")
	must(t, err)
	setup := func(t *testing.T) (*lab, refs.Ref, refs.Ref, string, ScriptMap) {
		l := fresh(t)
		base, legacy := withRuns(t, l, false)
		dir := l.project(t)
		write(t, dir, map[string]string{"code/model.py": string(script), "code/old.R": "x"})
		o, err := l.MapScripts(ctx, study, me, ScriptMapping{RequestID: "map", Entries: []MappingEntry{{base, "estimate.py", "code/model.py"}, {legacy, "old.R", "code/old.R"}}}, dir)
		return l, base, legacy, dir, decode[ScriptMap](t, o, err)
	}
	// Permission goes by the content that the entry was made of.
	for name, edit := range map[string]func(string){
		"there":   func(string) {},
		"changed": func(dir string) { write(t, dir, map[string]string{"code/model.py": "new"}) },
		"gone":    func(dir string) { must(t, os.Remove(dir+"/code/model.py")) },
	} {
		l, _, _, dir, m := setup(t)
		edit(dir)
		if _, err := l.ScriptStatus(ctx, study, dir); err != nil {
			t.Fatal(name, err)
		}
		l.refuse = func(_ string, targets []Target) error {
			if slices.Contains(targets, Target{Path: "code/model.py", SHA256: m.Entries[0].SHA256}) {
				return errRevoked
			}
			return nil
		}
		if got, err := l.ScriptStatus(ctx, study, dir); !errors.Is(err, errRevoked) || got != nil {
			t.Error(name, err)
		}
	}
	// The run of another entry says nothing about this one.
	l, base, legacy, dir, _ := setup(t)
	r := sampleColumns(t)["confirmed"].request()
	r.Columns[0].Script = "code/model.py"
	o, _ := l.imported(t, r, dir)
	status := func() Status {
		p, err := l.Preview(ctx, study, MatchRequest{Head: Head{RequestID: "p", ID: o.Ref.ID, BaseVersion: 1}, Column: "A", Run: base}, dir)
		must(t, err)
		return p.Status
	}
	l.distrust[legacy.ID] = true
	if _, _, err := l.ScriptMap(study); !errors.Is(err, errRevoked) || status() != Reproduced {
		t.Error("the entry of a run in order", err, status())
	}
	if list, err := l.ScriptStatus(ctx, study, dir); err != nil || len(list) != 1 || list[0].Scripts[0].State != "renamed" {
		t.Error(list, err)
	}
	l.refuse = func(_ string, targets []Target) error {
		if slices.ContainsFunc(targets, func(x Target) bool { return x.Path == "code/old.R" }) {
			return errRevoked
		}
		return nil
	}
	if _, err := l.ScriptStatus(ctx, study, dir); err != nil {
		t.Error("the file of an entry that is not used", err)
	}
	l.distrust[legacy.ID] = false
	// The trust ends while the runs are compared.
	l.refuse = func(_ string, targets []Target) error {
		l.distrust[base.ID] = slices.ContainsFunc(targets, func(x Target) bool { return x.Path != "" })
		return nil
	}
	if got, err := l.ScriptStatus(ctx, study, dir); !errors.Is(err, errRevoked) || got != nil {
		t.Error("the run was given up meanwhile", err)
	}
}
