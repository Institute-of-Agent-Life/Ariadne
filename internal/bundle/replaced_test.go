package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const (
	replacedTable = "data/notices.csv"
	replacedPanel = "data/panel.csv"
	replacedSide  = "data/measurement.json"
	replacedMark  = "REPLACED_ROW_5150"
)

type stored map[string][]byte

func storedKey(x branch.Source) string { b, _ := json.Marshal(x); return string(b) }
func (s stored) Open(x branch.Source) ([]byte, string, refs.Study, error) {
	b, ok := s[storedKey(x)]
	if !ok {
		return nil, "", refs.Study{}, os.ErrNotExist
	}
	return b, t04.SHA(b), refs.Study{ID: "t04", Synthetic: true}, nil
}

type replacing struct {
	*branch.Dispatcher
	runs, work, base string
	source           stored
	raw              map[string][]byte // what must stay here, by the case it belongs to
}

func measurementRef(version int) *refs.Ref {
	return &refs.Ref{Study: refs.Study{ID: "t04", Synthetic: true}, Kind: "measurement", ID: "m1", Version: version, SHA256: strings.Repeat(fmt.Sprint(version), 64)}
}
func measurementOf(version int, csv []byte) []byte {
	ref := measurementRef(version)
	b, _ := json.Marshal(map[string]any{"study": ref.Study, "measurement": ref, "csv_sha256": t04.SHA(csv)})
	return b
}

func newReplacing(t *testing.T, f *study.Fixture) *replacing {
	t.Helper()
	x := &replacing{runs: t.TempDir(), work: copyWork(t, f), source: stored{}, raw: map[string][]byte{}}
	t04.Copy(t, x.runs, f.Runs)
	g := *f.Suite
	g.Runs, g.Work = x.runs, x.work
	side := measurementOf(1, t04.Read(t, t04.Root+replacedPanel))
	x.base = archiveRunIn(t, &g, t04.Root+"A.manifest.json", "succeeded", func(m *baseline.Manifest) {
		m.Files = append(m.Files, baseline.Source{Path: replacedSide, Role: "input", SHA256: t04.SHA(side)})
	}, func(dir string) { t04.Write(t, dir+"/"+replacedSide, side) })
	var e error
	x.Dispatcher, e = branch.Open(x.runs, x.work)
	t04.Must(t, e)
	x.Inputs = x.source
	t.Cleanup(x.Close)
	return x
}

// propose replaces the notices with content of its own.
func (x *replacing) propose(t *testing.T, name string, data []byte, more ...branch.Replace) *branch.Proposal {
	t.Helper()
	run := refs.Ref{Study: refs.Study{ID: "t04", Synthetic: true}, Kind: "run", ID: x.base, SHA256: strings.Repeat("a", 64)}
	list := append(more, x.item(t, name, replacedTable, branch.Source{Output: &branch.Archived{Run: run, Path: name + ".csv"}}, data))
	p, e := x.Propose(branch.Input{RequestID: name, Base: branch.Base{Run: x.base}, Scope: "inputs", Reason: "PRIVATE_REASON_515", Label: "合成替换", Purpose: "合成替换", CreatedBy: "tester", Replace: list})
	t04.Must(t, e)
	return p
}
func (x *replacing) item(t *testing.T, name, file string, source branch.Source, data []byte) branch.Replace {
	x.source[storedKey(source)] = data
	x.raw[name+" "+file] = data
	return branch.Replace{Path: file, Role: "input", Old: t04.SHA(t04.Read(t, x.runs+"/"+x.base+"/evidence/files/"+file)), SHA256: t04.SHA(data), Source: source}
}
func (x *replacing) notices(t *testing.T, name string) []byte {
	old := t04.Read(t, x.runs+"/"+x.base+"/evidence/files/"+replacedTable)
	next := bytes.Replace(old, []byte("第1项"), []byte("第1项"+replacedMark+name), 1)
	if bytes.Equal(old, next) {
		t.Fatal("fixture mismatch")
	}
	return next
}

// Data that replaces an input is raw before any run has read it, wherever a copy
// of it lies.
func TestReplacedData(t *testing.T) {
	t.Parallel()
	f := study.New(t, false)
	x := newReplacing(t, f)
	q := Request{Profile: Handoff, Study: Study{ID: "t04", Synthetic: true}}
	look := func(p *branch.Proposal, name, status string) int {
		t.Helper()
		v, e := x.PreviewRequest(name, p.ID)
		t04.Must(t, e)
		if v.Status != status {
			t.Fatal(name, v.Status, v.Error)
		}
		return v.Version
	}
	x.propose(t, "proposed", x.notices(t, "proposed"))
	twice := x.propose(t, "previewed", x.notices(t, "previewed"))
	look(twice, "look-1", "succeeded")
	look(twice, "look-2", "succeeded")
	broken := x.propose(t, "broken", bytes.Replace(x.notices(t, "broken"), []byte("account"), []byte("owner"), 1))
	look(broken, "look-3", "failed")
	// A second try of the same researcher, with other data again and the table of
	// a measurement with its description.
	panel := bytes.Replace(t04.Read(t, t04.Root+replacedPanel), []byte("8.7229786"), []byte("9.7229786"), 1)
	ran := x.propose(t, "ran", x.notices(t, "ran"),
		x.item(t, "ran", replacedPanel, branch.Source{Measurement: measurementRef(2), File: "csv"}, panel),
		x.item(t, "ran", replacedSide, branch.Source{Measurement: measurementRef(2), File: "sidecar"}, measurementOf(2, panel)))
	x.propose(t, "pair", x.notices(t, "pair"),
		x.item(t, "pair", replacedPanel, branch.Source{Measurement: measurementRef(3), File: "csv"}, append(bytes.Clone(panel), "a01-2030-01,a01,2030-01,1\n"...)),
		x.item(t, "pair", replacedSide, branch.Source{Measurement: measurementRef(3), File: "sidecar"}, measurementOf(3, append(bytes.Clone(panel), "a01-2030-01,a01,2030-01,1\n"...))))
	version := look(ran, "look-4", "succeeded")
	a, e := x.Authorize("tester", "", []branch.Item{{Proposal: ran.ID, Version: version}}, 1)
	t04.Must(t, e)
	res, e := x.Run(branch.Request{Proposal: ran.ID, Authorization: a.ID, RequestID: "ran-formal", RequestedBy: "tester"})
	t04.Must(t, e)
	if res.Status != "succeeded" {
		t.Fatal(res)
	}
	// Copies under names that say nothing.
	j, e := x.Jobs().Get(jobs.ID("look-1"))
	t04.Must(t, e)
	places := []string{"tasks/" + j.TaskID + "/inputs/", "proposals/" + f.Proposal + "/previews/1/", "drafts/", "worktrees/one/", "notes/t04/"}
	copies := map[string]string{}
	for name, b := range x.raw {
		for _, dir := range places {
			p := dir + "copy-" + t04.SHA([]byte(name))[:8]
			t04.Write(t, x.work+"/"+p, b)
			copies["workspace/"+p] = name
		}
	}

	file, lean := emit(t, x.runs, x.work, q, "lean")
	for name, b := range x.raw {
		for p, data := range lean.members {
			if bytes.Contains(data, b) {
				t.Errorf("%s is in %s", name, p)
			}
		}
		seen := 0
		for _, it := range lean.m.Items {
			if it.SHA256 != t04.SHA(b) {
				continue
			}
			seen++
			if it.Class != Raw || it.Decision != Withhold || it.Reason != ExcludedRaw {
				t.Errorf("%s: %+v", name, it)
			}
			delete(copies, it.Path)
		}
		if seen <= len(places) {
			t.Error(name, "listed", seen, "times")
		}
	}
	if len(copies) != 0 {
		t.Error("not on the list", copies)
	}
	for p, data := range lean.members {
		if bytes.Contains(data, []byte(replacedMark)) {
			t.Error("a row is in", p)
		}
	}
	lent := t.TempDir() + "/lean"
	rep, e := Open(file, lent)
	t04.Must(t, e)
	for name, b := range x.raw {
		if !slices.ContainsFunc(rep.Gaps, func(g Gap) bool { return g.Kind == Withheld && g.SHA256 == t04.SHA(b) }) {
			t.Error("the receiver is not told", name)
		}
	}
	// Whoever opened it can look at it again. The data are still named.
	again, e := Preview(lent+"/runs", lent+"/workspace", q)
	if e != nil {
		t.Fatalf("%#v", e)
	}
	for name, b := range x.raw {
		if !slices.ContainsFunc(again.Items, func(it Item) bool { return it.SHA256 == t04.SHA(b) && it.Reason == ExcludedRaw }) {
			t.Error("no longer on the list", name)
		}
	}

	q.Settings.IncludeRaw = true
	file, full := emit(t, x.runs, x.work, q, "full")
	for name, b := range x.raw {
		if !slices.ContainsFunc(slices.Collect(maps.Values(full.members)), func(data []byte) bool { return bytes.Equal(data, b) }) {
			t.Error("missing", name)
		}
	}
	rep, e = Open(file, t.TempDir()+"/full")
	t04.Must(t, e)
	if r := runCheck(t, rep, res.Run); !r.Readable || !r.Recheckable || !r.Rerunnable {
		t.Errorf("%+v", r)
	}

	for bits := range 16 {
		q := sharing(bits)
		plan, e := Preview(x.runs, x.work, q)
		if q.Settings.Scripts && !q.Settings.FileNames {
			// The scripts name files, as those of any study here do.
			var refusal *Error
			if !errors.As(e, &refusal) || refusal.Code != Restricted || bytes.Contains([]byte(fmt.Sprintf("%#v", e)), []byte(replacedMark)) {
				t.Errorf("%d: %#v", bits, e)
			}
			continue
		}
		if e != nil {
			t.Fatalf("%#v", e)
		}
		_, shared := emit(t, x.runs, x.work, q, fmt.Sprint("share-", bits))
		for p, data := range shared.members {
			if bytes.Contains(data, []byte(replacedMark)) {
				t.Error("shared row", bits, p)
			}
			for name, b := range x.raw {
				if bytes.Equal(data, b) {
					t.Error("shared", bits, name, p)
				}
			}
		}
		if bytes.Contains(t04.JSON(t, plan), []byte(replacedMark)) {
			t.Error("row in the share preview", bits)
		}
	}
}

// A proposal that does not say clearly what it replaces may stand for any data.
func TestReplacedUnclear(t *testing.T) {
	t.Parallel()
	f := study.New(t, false)
	x := newReplacing(t, f)
	data := x.notices(t, "unclear")
	p := x.propose(t, "unclear", data)
	t04.Write(t, x.work+"/proposals/"+f.Proposal+"/previews/1/copy", data)
	file := x.work + "/proposals/" + p.ID + "/proposal.json"
	good := t04.Read(t, file)
	sha := t04.SHA(data)
	kept := x.work + "/proposals/" + p.ID + "/source/replace/" + sha
	q := Request{Profile: Handoff, Study: Study{ID: "t04", Synthetic: true}}
	for name, change := range map[string]func(){
		"cut off":       func() { t04.Write(t, file, good[:len(good)/2]) },
		"empty":         func() { t04.Write(t, file, nil) },
		"another shape": func() { t04.Write(t, file, bytes.Replace(good, []byte(`"replace":[`), []byte(`"replace":["x",`), 1)) },
		"no list":       func() { t04.Write(t, file, bytes.Replace(good, []byte(`"replace"`), []byte(`"replaced"`), 1)) },
		"another scope": func() {
			t04.Write(t, file, bytes.Replace(good, []byte(`"scope":"inputs"`), []byte(`"scope":"batch"`), 1))
		},
		"another digest": func() {
			t04.Write(t, file, bytes.Replace(good, []byte(`"sha256":"`+sha), []byte(`"sha256":"`+t04.SHA(nil)), 1))
		},
		"no digest":       func() { t04.Write(t, file, bytes.Replace(good, []byte(`"sha256":"`+sha), []byte(`"sha256":"`), 1)) },
		"another role":    func() { t04.Write(t, file, bytes.Replace(good, []byte(`"role":"input"`), []byte(`"role":"other"`), 1)) },
		"proposal lost":   func() { t04.Must(t, os.Remove(file)) },
		"content changed": func() { t04.Write(t, kept, append(bytes.Clone(data), '\n')) },
		"both damaged":    func() { t04.Write(t, file, good[:len(good)/2]); t04.Must(t, os.Remove(kept)) },
		"content lost":    func() { t04.Must(t, os.Remove(kept)) },
	} {
		change()
		if now, e := os.ReadFile(file); e == nil && bytes.Equal(now, good) && !strings.HasPrefix(name, "content") {
			t.Fatal("fixture mismatch", name)
		}
		_, e := Preview(x.runs, x.work, q)
		var refusal *Error
		if !errors.As(e, &refusal) || refusal.Code != Unclassified || !slices.ContainsFunc(refusal.Paths, func(at string) bool { return strings.Contains(at, p.ID) }) {
			t.Errorf("%s: %#v", name, e)
		}
		share := sharing(0)
		for _, share.Settings.IncludeRaw = range []bool{false, true} {
			if _, e = Preview(x.runs, x.work, share); e == nil {
				t.Errorf("%s: shared", name)
			}
		}
		t04.Write(t, file, good)
		t04.Write(t, kept, data)
	}
	if _, e := Preview(x.runs, x.work, q); e != nil {
		t.Fatalf("%#v", e)
	}
}
