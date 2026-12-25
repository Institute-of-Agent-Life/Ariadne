package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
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

// script replaces the pipeline by one with some lines more, after its first table.
func (x *replacing) script(t *testing.T, lines string) branch.Replace {
	t.Helper()
	const file, at = "scripts/pipeline.py", "    unit_rows = []\n"
	old := t04.Read(t, x.runs+"/"+x.base+"/evidence/files/"+file)
	next := bytes.Replace(old, []byte(at), []byte(lines+at), 1)
	if bytes.Equal(old, next) {
		t.Fatal("fixture mismatch")
	}
	source := branch.Source{Script: &branch.ScriptSource{Upload: t04.SHA(next)}}
	x.source[storedKey(source)] = next
	return branch.Replace{Path: file, Role: "script", Old: t04.SHA(old), SHA256: t04.SHA(next), Source: source}
}
func (x *replacing) send(t *testing.T, in branch.Input) *branch.Proposal {
	t.Helper()
	in.Base, in.Reason, in.Label, in.Purpose, in.CreatedBy = branch.Base{Run: x.base}, "PRIVATE_REASON_515", "合成替换", "合成替换", "tester"
	p, e := x.Propose(in)
	t04.Must(t, e)
	if p.Code != nil {
		x.allow(t, p)
	}
	return p
}

// allow grants the preview and the run of one proposal with other scripts.
func (x *replacing) allow(t *testing.T, p *branch.Proposal) {
	t.Helper()
	v, e := baseline.OpenVerified(x.runs + "/" + x.base)
	t04.Must(t, e)
	defer v.Close()
	o, scripts := policy.Object{Study: "t04", Synthetic: jobs.Synthetic, BaseRunSHA256: v.RunSHA256(), Scopes: []string{p.Scope}}, map[string]string{}
	for _, f := range v.Record.Files {
		if f.Role == "script" {
			scripts[f.Path] = f.SHA256
		}
	}
	raw, e := branch.ReadChange(x.Workspace(), p.Code.ID)
	t04.Must(t, e)
	o, e = policy.ChangedObject(o, scripts, raw)
	t04.Must(t, e)
	rules, e := policy.Current(x.Jobs(), refs.Study{ID: "t04", Synthetic: true})
	t04.Must(t, e)
	version := rules.Version
	rules.Study, rules.Synthetic = "t04", jobs.Synthetic
	for _, action := range []string{"preview", "run_derived"} {
		rules.Grants = append(rules.Grants, policy.Grant{ID: action + "-" + p.RequestID, Fingerprint: policy.Local(), Action: action, Object: o, ExpiresAt: time.Now().Add(time.Hour)})
	}
	t04.Must(t, policy.Publish(x.Jobs(), rules, true, version))
}
func (x *replacing) run(t *testing.T, p *branch.Proposal) string {
	t.Helper()
	v, e := x.PreviewRequest("look-"+p.RequestID, p.ID)
	t04.Must(t, e)
	a, e := x.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
	if e != nil {
		t.Fatal(p.RequestID, v.Status, v.Error, e)
	}
	res, e := x.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "run-" + p.RequestID, RequestedBy: "tester"})
	t04.Must(t, e)
	if res.Status != "succeeded" {
		t.Fatal(p.RequestID, res)
	}
	return res.Run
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
	// A program that writes to its table leaves a copy that has a digest of its
	// own, whatever the proposal was about.
	writes := x.script(t, "    open(\"data/notices.csv\", \"a\").write(\"\\n\")\n")
	tampered := x.propose(t, "tampered", x.notices(t, "tampered"), writes)
	x.allow(t, tampered)
	look(tampered, "look-5", "failed")
	code := x.send(t, branch.Input{RequestID: "rewritten", Scope: "code", Code: &branch.Code{ID: tampered.Code.ID, SHA256: tampered.Code.SHA256, Impact: branch.Impact{Scope: "batch", Keys: []string{}}}})
	v, e := x.PreviewRequest("look-6", code.ID)
	t04.Must(t, e)
	altered := 0
	for p, id := range map[string]string{"look-5": tampered.ID, "look-6": code.ID} {
		n := map[string]int{"look-5": 1, "look-6": v.Version}[p]
		b := t04.Read(t, fmt.Sprintf("%s/proposals/%s/previews/%d/source/%s", x.work, id, n, replacedTable))
		if !bytes.HasSuffix(b, []byte("\n\n")) {
			t.Fatal(p, "the copy is as it was")
		}
		x.raw["rewritten in "+p] = b // no proposal names this digest
	}
	// Copies under names that say nothing.
	j, e := x.Jobs().Get(jobs.ID("look-1"))
	t04.Must(t, e)
	places := []string{"tasks/" + j.TaskID + "/inputs/", "proposals/" + f.Proposal + "/previews/1/", "drafts/", "worktrees/one/", "notes/t04@synthetic/"}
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
	original := t04.Read(t, x.runs+"/"+x.base+"/evidence/files/"+replacedTable)
	for _, it := range lean.m.Items {
		if strings.HasPrefix(it.Path, "workspace/") && strings.Contains(it.Path, "/source/") && strings.HasSuffix(it.Path, "/"+replacedTable) {
			altered++
			if it.Class != Raw || it.Decision != Withhold || it.Reason != ExcludedRaw {
				t.Errorf("%+v", it)
			}
		}
	}
	if altered == 0 {
		t.Error("no copy in the place of an input")
	}
	for p, data := range lean.members {
		if bytes.Contains(data, original) {
			t.Error("the original table is in", p)
		}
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
	restated := func(edit func(*branch.Proposal)) []byte {
		var p branch.Proposal
		t04.Must(t, json.Unmarshal(good, &p))
		edit(&p)
		b, e := json.Marshal(p)
		t04.Must(t, e)
		return b
	}
	if !bytes.Equal(restated(func(*branch.Proposal) {}), good) {
		t.Fatal("fixture mismatch")
	}
	ordinary := restated(func(p *branch.Proposal) { p.Scope, p.Replace = "batch", nil })
	for name, change := range map[string]func(){
		"as if ordinary":          func() { t04.Write(t, file, ordinary); t04.Must(t, os.Remove(kept)) },
		"as if ordinary by right": func() { t04.Write(t, file, signed(t, ordinary)); t04.Must(t, os.Remove(kept)) },
		"another change by right": func() {
			t04.Write(t, file, signed(t, restated(func(p *branch.Proposal) { p.Changes = []branch.Change{} })))
		},
		"another base by right": func() {
			t04.Write(t, file, signed(t, restated(func(p *branch.Proposal) { p.Base.RunSHA256 = strings.Repeat("a", 64) })))
		},
		"one more line at the end": func() { t04.Write(t, file, append(bytes.Clone(good), '\n')) },
		"cut off":                  func() { t04.Write(t, file, good[:len(good)/2]) },
		"empty":                    func() { t04.Write(t, file, nil) },
		"another shape":            func() { t04.Write(t, file, bytes.Replace(good, []byte(`"replace":[`), []byte(`"replace":["x",`), 1)) },
		"no list":                  func() { t04.Write(t, file, bytes.Replace(good, []byte(`"replace"`), []byte(`"replaced"`), 1)) },
		"another scope": func() {
			t04.Write(t, file, bytes.Replace(good, []byte(`"scope":"inputs"`), []byte(`"scope":"batch"`), 1))
		},
		"another digest": func() {
			t04.Write(t, file, bytes.Replace(good, []byte(`"sha256":"`+sha), []byte(`"sha256":"`+t04.SHA(nil)), 1))
		},
		"no digest":    func() { t04.Write(t, file, bytes.Replace(good, []byte(`"sha256":"`+sha), []byte(`"sha256":"`), 1)) },
		"another role": func() { t04.Write(t, file, bytes.Replace(good, []byte(`"role":"input"`), []byte(`"role":"other"`), 1)) },
		"script now": func() {
			t04.Write(t, file, bytes.Replace(good, []byte(`"role":"input"`), []byte(`"role":"script"`), 1))
		},
		"script by right": func() {
			t04.Write(t, file, signed(t, bytes.Replace(good, []byte(`"role":"input"`), []byte(`"role":"script"`), 1)))
		},
		"role twice": func() {
			t04.Write(t, file, bytes.Replace(good, []byte(`"role":"input"`), []byte(`"role":"script","role":"input"`), 1))
		},
		"role in capitals": func() {
			t04.Write(t, file, bytes.Replace(good, []byte(`"role":"input"`), []byte(`"role":"input","Role":"script"`), 1))
		},
		"another path":    func() { t04.Write(t, file, bytes.Replace(good, []byte(replacedTable), []byte("data/other.csv"), 1)) },
		"proposal lost":   func() { t04.Must(t, os.Remove(file)) },
		"content changed": func() { t04.Write(t, kept, append(bytes.Clone(data), '\n')) },
		"both damaged":    func() { t04.Write(t, file, good[:len(good)/2]); t04.Must(t, os.Remove(kept)) },
		"content lost":    func() { t04.Must(t, os.Remove(kept)) },
	} {
		change()
		if now, e := os.ReadFile(file); e == nil && bytes.Equal(now, good) && !strings.HasPrefix(name, "content") {
			t.Fatal("fixture mismatch", name)
		}
		for _, q.Settings.IncludeRaw = range []bool{false, true} {
			_, e := Preview(x.runs, x.work, q)
			var refusal *Error
			if !errors.As(e, &refusal) || refusal.Code != Unclassified || !slices.ContainsFunc(refusal.Paths, func(at string) bool { return strings.Contains(at, p.ID) }) {
				t.Errorf("%s: %v %#v", name, q.Settings.IncludeRaw, e)
			}
		}
		share := sharing(0)
		for _, share.Settings.IncludeRaw = range []bool{false, true} {
			if _, e := Preview(x.runs, x.work, share); e == nil {
				t.Errorf("%s: shared", name)
			}
		}
		t04.Write(t, file, good)
		t04.Write(t, kept, data)
	}
	if !bytes.Equal(signed(t, good), good) {
		t.Error("the digest of the test is not that of a proposal")
	}
	if _, e := Preview(x.runs, x.work, q); e != nil {
		t.Fatalf("%#v", e)
	}
}

// signed gives a proposal the digest of what it says now.
func signed(t *testing.T, raw []byte) []byte {
	t.Helper()
	var x map[string]any
	t04.Must(t, json.Unmarshal(raw, &x))
	old := x["content_sha256"].(string)
	delete(x, "content_sha256")
	delete(x, "created_at")
	return bytes.ReplaceAll(raw, []byte(old), []byte(t04.SHA(t04.JSON(t, x))))
}

// A handoff has all that a run with other inputs or scripts rests on. Without the
// raw data the runs that they came from can still be read.
func TestReplacedFromRun(t *testing.T) {
	t.Parallel()
	f := study.New(t, false)
	x := newReplacing(t, f)
	g := *f.Suite
	g.Runs, g.Work = x.runs, x.work
	const file, made = "scripts/pipeline.py", "outputs/out/notices.csv"
	next := bytes.Replace(t04.Read(t, t04.Root+file), []byte("    print(\"N=\""), []byte("    (OUT/\"notices.csv\").write_text(Path(\"data/notices.csv\").read_text().replace(\"第1项\", \"第1项"+replacedMark+"\", 1))\n    print(\"N=\""), 1)
	upstream := archiveRunIn(t, &g, t04.Root+"A.manifest.json", "succeeded", func(m *baseline.Manifest) {
		m.Steps[0].Outputs = append(m.Steps[0].Outputs, "out/notices.csv")
		for i := range m.Files {
			if m.Files[i].Path == file {
				m.Files[i].SHA256 = t04.SHA(next)
			}
		}
	}, func(dir string) { t04.Write(t, dir+"/"+file, next) })
	_, e := baseline.Compare(x.runs+"/"+upstream, io.Discard)
	t04.Must(t, e)
	of := func(p string) branch.Source {
		return branch.Source{Output: &branch.Archived{Run: refs.Ref{Study: refs.Study{ID: "t04", Synthetic: true}, Kind: "run", ID: upstream, SHA256: strings.Repeat("a", 64)}, Path: p}}
	}
	put := func(p string) branch.Replace {
		return x.item(t, p, replacedTable, of(p), t04.Read(t, x.runs+"/"+upstream+"/outputs/"+p))
	}
	quiet := x.script(t, "    # nothing else\n")
	runs := map[string]string{}
	for name, list := range map[string][]branch.Replace{"data": {put("out/notices.csv")}, "script": {quiet}, "mixed": {put("out/notices.csv"), quiet}} {
		runs[name] = x.run(t, x.send(t, branch.Input{RequestID: name, Scope: "inputs", Replace: list}))
	}
	script, e := x.Proposal(proposalOf(t, x, runs["script"]))
	t04.Must(t, e)
	runs["code"] = x.run(t, x.send(t, branch.Input{RequestID: "code", Scope: "code", Code: &branch.Code{ID: script.Code.ID, SHA256: script.Code.SHA256, Impact: branch.Impact{Scope: "batch", Keys: []string{}}}}))
	// It is only proposed. The comparison of the upstream run read this table.
	x.send(t, branch.Input{RequestID: "names", Scope: "inputs", Replace: []branch.Replace{put("out/sample.csv")}})

	// One that puts a table of every run in the place of its input. The proposal
	// does not name the digest, but the receiver can still read those runs.
	const members = "outputs/out/membership.csv"
	puts := x.send(t, branch.Input{RequestID: "puts", Scope: "inputs", Replace: []branch.Replace{x.script(t, "    Path(\"data/notices.csv\").write_bytes((OUT/\"membership.csv\").read_bytes())\n")}})
	if v, e := x.PreviewRequest("look-puts", puts.ID); e != nil || v.Status != "failed" || !bytes.Equal(t04.Read(t, x.work+"/proposals/"+puts.ID+"/previews/1/source/"+replacedTable), t04.Read(t, x.runs+"/"+upstream+"/"+members)) {
		t.Fatal("fixture mismatch", v, e)
	}

	q := Request{Profile: Handoff, Study: Study{ID: "t04", Synthetic: true}, Settings: Settings{IncludeRaw: true}}
	zip, full := emit(t, x.runs, x.work, q, "full")
	for _, p := range []string{".json", ".files/" + quiet.SHA256} {
		if full.members["workspace/code_changes/"+script.Code.ID+p] == nil {
			t.Error("not in the handoff", p)
		}
	}
	change := "workspace/code_changes/" + script.Code.ID
	for _, piece := range []string{change + ".json", change + ".files/" + quiet.SHA256} {
		at := x.work + strings.TrimPrefix(piece, "workspace")
		data := t04.Read(t, at)
		for name, spoil := range map[string]func(){
			"lost":    func() { t04.Must(t, os.Remove(at)) },
			"altered": func() { t04.Write(t, at, append(bytes.Clone(data), '\n')) },
		} {
			spoil()
			for _, q.Settings.IncludeRaw = range []bool{false, true} {
				_, e := Preview(x.runs, x.work, q)
				var refusal *Error
				if !errors.As(e, &refusal) || refusal.Code != Unclassified || !slices.Contains(refusal.Paths, piece) {
					t.Errorf("%s %s: %#v", name, piece, e)
				}
			}
			t04.Write(t, at, data)
		}
	}
	target := t.TempDir() + "/full"
	rep, e := Open(zip, target)
	t04.Must(t, e)
	for name, id := range runs {
		if r := runCheck(t, rep, id); !r.Readable || !r.Recheckable || !r.Rerunnable {
			t.Errorf("%s: %+v", name, r)
		}
		if e := specdiff.VerifyDerived(target+"/runs", target+"/workspace", id); e != nil {
			t.Error(name, e)
		}
	}

	q.Settings.IncludeRaw = false
	zip, lean := emit(t, x.runs, x.work, q, "lean")
	for p, data := range lean.members {
		if bytes.Contains(data, []byte(replacedMark)) && !strings.HasSuffix(p, file) {
			t.Error("a row is in", p)
		}
	}
	target = t.TempDir() + "/lean"
	rep, e = Open(zip, target)
	t04.Must(t, e)
	for _, r := range rep.Runs {
		if !r.Readable || r.Recheckable {
			t.Errorf("%+v", r)
		}
	}
	for _, p := range []string{made, members, "outputs/out/sample.csv"} {
		if !slices.ContainsFunc(rep.Gaps, func(g Gap) bool { return g.Kind == Withheld && g.Path == "runs/"+upstream+"/"+p }) {
			t.Error("the receiver is not told of", p)
		}
	}
	// Its published comparison is taken as it is, so it has to be whole.
	published := target + "/runs/" + upstream + "/comparison.json"
	whole := t04.Read(t, published)
	for part, indent := range map[string]string{"membership_details": "  ", "numeric_details": "  ", "estimate": "    "} {
		// The rest stays as it was written, or the bytes alone would tell.
		before, rest, begins := bytes.Cut(whole, []byte("\n"+indent+`"`+part+`": {`))
		_, after, ends := bytes.Cut(rest, []byte("\n"+indent+"},"))
		b := slices.Concat(before, after)
		if !begins || !ends || !json.Valid(b) {
			t.Fatal("fixture mismatch", part)
		}
		t04.Write(t, published, b)
		rep, e := Check(target, nil)
		t04.Must(t, e)
		if r := runCheck(t, rep, upstream); r.Readable || r.Recheckable {
			t.Errorf("without %s: %+v", part, r)
		}
		left := map[string]string{made: t04.SHA(t04.Read(t, x.runs+"/"+upstream+"/"+made))}
		for _, it := range lean.m.Items {
			if rel, ok := strings.CutPrefix(it.Path, "runs/"+upstream+"/"); ok && it.Reason == ExcludedRaw {
				left[rel] = it.SHA256
			}
		}
		if v, _, e := baseline.OpenPartial(target+"/runs/"+upstream, left); e == nil {
			v.Close()
			t.Error("opened without", part)
		}
		t04.Write(t, published, whole)
		if v, absent, e := baseline.OpenPartial(target+"/runs/"+upstream, left); e != nil || len(absent) == 0 {
			t.Error("a whole one is refused", e)
		} else {
			v.Close()
		}
	}
	// What was left out can be put back.
	t04.Write(t, target+"/runs/"+upstream+"/"+made, t04.Read(t, x.runs+"/"+upstream+"/"+made))
	if rep, e = Check(target, nil); e != nil || !runCheck(t, rep, upstream).Readable {
		t.Errorf("%+v %v", rep, e)
	}
	t04.Must(t, os.Remove(target+"/runs/"+upstream+"/"+made))

	again, e := Preview(target+"/runs", target+"/workspace", q)
	if e != nil {
		t.Fatalf("%#v", e)
	}
	if !slices.ContainsFunc(again.Items, func(it Item) bool { return it.Path == "runs/"+upstream+"/"+made && it.Reason == ExcludedRaw }) {
		t.Error("no longer on the list")
	}

	// Any other table that is not there is a loss, also if the list calls it raw.
	const lost = "outputs/out/frame.csv"
	gone := t.TempDir()
	replaceMember(t, zip, gone+"/gone.zip", "runs/"+upstream+"/"+lost, true)
	delete(lean.members, "runs/"+upstream+"/"+lost)
	for i, it := range lean.m.Items {
		if it.Path == "runs/"+upstream+"/"+lost {
			lean.m.Items[i].Decision, lean.m.Items[i].Reason, lean.m.Items[i].Class = Withhold, ExcludedRaw, Raw
		}
	}
	var forged bytes.Buffer
	t04.Must(t, (&snapshot{Plan: Plan{Index: lean.m.Index, PreviewSHA256: digest(lean.m.Index)}, members: lean.members}).encode(&forged))
	t04.Write(t, gone+"/forged.zip", forged.Bytes())
	for _, name := range []string{"gone", "forged"} {
		rep, e := Open(gone+"/"+name+".zip", gone+"/"+name)
		t04.Must(t, e)
		if r := runCheck(t, rep, upstream); r.Readable {
			t.Error(name, "is readable")
		}
		if _, e = Preview(gone+"/"+name+"/runs", gone+"/"+name+"/workspace", q); e == nil {
			t.Error(name, "can be handed on")
		}
	}
}

// What a run registers and what lay in the place of an input is raw. Nothing else
// that a run saw is.
func TestRawData(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sha := func(s string) string { return t04.SHA([]byte(s)) }
	change := func(p, before, after string) baseline.Change {
		return baseline.Change{Path: p, BeforeSHA256: before, AfterSHA256: after}
	}
	file := func(p, role, digest string) baseline.FileRecord {
		return baseline.FileRecord{Snapshot: baseline.Snapshot{Path: p, SHA256: digest}, Role: role}
	}
	t04.Write(t, dir+"/one/manifest.json", t04.JSON(t, baseline.Manifest{Files: []baseline.Source{{Path: "a.csv", Role: "input", SHA256: sha("stated")}, {Path: "b.py", Role: "script", SHA256: sha("code")}}}))
	body := t04.JSON(t, baseline.Record{
		Files:              []baseline.FileRecord{file("a.csv", "input", sha("kept")), file("b.py", "script", sha("code"))},
		OriginalsUnchanged: []baseline.Change{change("a.csv", sha("kept"), sha("original"))},
		EvidenceChanged:    []baseline.Change{change("evidence/files/a.csv", sha("kept"), sha("archive")), change("outputs/a.csv", sha("table"), "")},
		Steps: []baseline.StepRecord{{Before: []baseline.Change{change("a.csv", sha("kept"), sha("first"))}, After: []baseline.Change{change("a.csv", sha("kept"), sha("last"))}},
			{Before: []baseline.Change{change("b.py", sha("code"), sha("other code"))}, After: []baseline.Change{change("a.csv", "", sha("")), change("out.csv", sha("table"), sha("other table"))}}},
	})
	t04.Write(t, dir+"/one/run.json", body)
	root, e := os.OpenRoot(dir)
	t04.Must(t, e)
	defer root.Close()
	raw, want := newRawData(), map[string]bool{}
	t04.Must(t, raw.run(root, "one"))
	for _, s := range []string{"stated", "kept", "original", "archive", "first", "last"} {
		want[sha(s)] = true
	}
	if !maps.Equal(raw.inputs, want) {
		t.Errorf("%v, want %v", raw.inputs, want)
	}
	p := branch.Proposal{ID: "p"}
	p.Base = branch.Base{Run: "one", RunSHA256: sha("another")}
	if raw.proposal(&p) || raw.placed("workspace/proposals/p/previews/1/source/a.csv") {
		t.Error("taken for a proposal on this run")
	}
	p.Base.RunSHA256 = t04.SHA(body)
	if !raw.proposal(&p) || !raw.placed("workspace/proposals/p/previews/1/source/a.csv") || raw.placed("workspace/proposals/p/previews/1/source/b.py") || raw.placed("workspace/proposals/q/previews/1/source/a.csv") {
		t.Error("the places of its inputs", raw.places)
	}
}

// Only the place of an input makes what lies there raw. A program writes its tables
// next to it, and the receiver must not take the word of the list for them.
func TestReplacedPlace(t *testing.T) {
	t.Parallel()
	f := study.New(t, false)
	x := newReplacing(t, f)
	const table = "out/product_month.csv"
	id := x.run(t, x.send(t, branch.Input{RequestID: "quiet", Scope: "inputs", Replace: []branch.Replace{x.script(t, "    # nothing else\n")}}))
	look := "workspace/proposals/" + proposalOf(t, x, id) + "/previews/1/source/"
	made := "runs/" + id + "/outputs/" + table
	q := Request{Profile: Handoff, Study: Study{ID: "t04", Synthetic: true}}
	_, lean := emit(t, x.runs, x.work, q, "lean")
	if lean.members[made] == nil || !bytes.Equal(lean.members[made], lean.members[look+table]) {
		t.Fatal("fixture mismatch")
	}
	for name, tc := range map[string]struct {
		left     []string // out of the handoff, as if it were raw
		at       string   // a file with the digest of the table
		readable bool
	}{
		"nothing more":           {nil, "", true},
		"output of the preview":  {[]string{made, look + table}, "", false},
		"script of the preview":  {[]string{made}, look + "scripts/estimate.py", false},
		"control of the preview": {[]string{made}, look + "model.json", false},
		"unknown place":          {[]string{made}, look + "data/none.csv", false},
		"input of the preview":   {[]string{made}, look + replacedTable, true},
		"input, in capitals":     {[]string{made}, look + "data/NOTICES.csv", true},
	} {
		t.Run(name, func(t *testing.T) {
			sha := t04.SHA(lean.members[made])
			index, members := lean.m.Index, maps.Clone(lean.members)
			index.Items = slices.Clone(index.Items)
			if tc.at != "" {
				index.Items = slices.DeleteFunc(index.Items, func(it Item) bool { return strings.EqualFold(it.Path, tc.at) })
				delete(members, tc.at)
				index.Items = append(index.Items, Item{tc.at, Raw, sha, Withhold, ExcludedRaw})
			}
			for i, it := range index.Items {
				if slices.Contains(tc.left, it.Path) {
					index.Items[i] = Item{it.Path, Raw, it.SHA256, Withhold, ExcludedRaw}
					delete(members, it.Path)
				}
			}
			dir := t.TempDir()
			var zip bytes.Buffer
			t04.Must(t, (&snapshot{Plan: Plan{Index: index, PreviewSHA256: digest(index)}, members: members}).encode(&zip))
			t04.Write(t, dir+"/forged.zip", zip.Bytes())
			rep, e := Open(dir+"/forged.zip", dir+"/out")
			t04.Must(t, e)
			if r := runCheck(t, rep, id); r.Readable != tc.readable {
				t.Errorf("%+v", r)
			}
			if _, e = Preview(dir+"/out/runs", dir+"/out/workspace", q); (e == nil) != tc.readable {
				t.Errorf("handed on: %#v", e)
			}
		})
	}
}

// A run can write to its input after the preview was shown. Only the archive tells
// what it saw then, and that is raw as well, as is every record that repeats it.
func TestReplacedRewritten(t *testing.T) {
	t.Parallel()
	f := study.New(t, false)
	x := newReplacing(t, f)
	const copied = "out/frame.csv"
	late := x.script(t, `    import atexit, shutil, sys
    if "--preview" not in sys.argv:
        atexit.register(lambda: (open("data/notices.csv", "a").write("\n"), shutil.copyfile("data/notices.csv", "out/frame.csv")))
`)
	p := x.propose(t, "rewritten", x.notices(t, "rewritten"), late)
	x.allow(t, p)
	v, e := x.PreviewRequest("look", p.ID)
	t04.Must(t, e)
	a, e := x.Authorize("tester", "", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
	if e != nil {
		t.Fatal(v.Status, v.Error, e)
	}
	res, e := x.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: "formal", RequestedBy: "tester"})
	t04.Must(t, e)
	made := "runs/" + res.Run + "/outputs/" + copied
	table := t04.Read(t, x.runs+"/"+res.Run+"/outputs/"+copied)
	if res.Reason != "preview_mismatch" || !bytes.Contains(table, []byte(replacedMark)) || !bytes.HasSuffix(table, []byte("\n\n")) {
		t.Fatal("fixture mismatch", res)
	}
	j, e := x.Jobs().Get(jobs.ID("look"))
	t04.Must(t, e)
	turns := "workspace/tasks/" + j.TaskID + "/turns/9/"
	call := t04.JSON(t, map[string]any{"path": "a.csv", "content": string(table)})
	left := map[string][]byte{
		made:                   table,
		turns + "copy":         table,
		turns + "text.json":    t04.JSON(t, map[string]any{"parts": []any{map[string]string{"text": string(table)}}}),
		turns + "call.json":    t04.JSON(t, map[string]any{"arguments": string(call)}),
		turns + "second.jsonl": append([]byte("{}\n"), call...),
	}
	const words = "a sentence of a reply that is no table"
	kept := map[string][]byte{
		turns + "words.json": t04.JSON(t, map[string]string{"text": words, "short": "\n", "none": ""}),
		turns + "plain":      []byte(words),
	}
	for _, files := range []map[string][]byte{left, kept} {
		for name, data := range files {
			if name != made {
				t04.Write(t, x.work+strings.TrimPrefix(name, "workspace"), data)
			}
		}
	}
	q := Request{Profile: Handoff, Study: Study{ID: "t04", Synthetic: true}}
	zip, lean := emit(t, x.runs, x.work, q, "lean")
	for name, data := range lean.members {
		if bytes.Contains(data, []byte(replacedMark)) {
			t.Error("a row is in", name)
		}
	}
	for name := range left {
		i := slices.IndexFunc(lean.m.Items, func(it Item) bool { return it.Path == name })
		if i < 0 || lean.m.Items[i].Decision != Withhold || lean.m.Items[i].Reason != ExcludedRaw {
			t.Error(name, i)
		}
	}
	for name := range kept {
		if lean.members[name] == nil {
			t.Error("not in the handoff", name)
		}
	}
	target := t.TempDir() + "/lean"
	rep, e := Open(zip, target)
	t04.Must(t, e)
	if r := runCheck(t, rep, res.Run); !r.Readable || r.Recheckable {
		t.Errorf("%+v", r)
	}
	if _, e = Preview(target+"/runs", target+"/workspace", q); e != nil {
		t.Errorf("not handed on: %#v", e)
	}
	q.Settings.IncludeRaw = true
	zip, full := emit(t, x.runs, x.work, q, "full")
	for name, data := range left {
		if !bytes.Equal(full.members[name], data) {
			t.Error("not in the whole handoff", name)
		}
	}
	rep, e = Open(zip, t.TempDir()+"/full")
	t04.Must(t, e)
	if r := runCheck(t, rep, res.Run); !r.Readable {
		t.Errorf("%+v", r)
	}
}

// Such a change of code cannot be proposed any more, but one may be on record. Its
// differences repeat the table line by line.
func TestReplacedAsScript(t *testing.T) {
	t.Parallel()
	f := study.New(t, false)
	x := newReplacing(t, f)
	const file = "scripts/estimate.R"
	data := x.notices(t, "script")
	x.propose(t, "script", data)
	old := t04.SHA(t04.Read(t, x.runs+"/"+x.base+"/evidence/files/"+file))
	record := func(content []byte) (*branch.Code, string) {
		job, files := "replace", []map[string]string{{"path": file, "op": "modify", "before_sha256": old, "after_sha256": t04.SHA(content), "kind": "code"}}
		id := "cc-" + t04.SHA(t04.JSON(t, map[string]any{"job": job, "files": files}))[:32]
		diff := "--- a\n+++ b\n+" + strings.ReplaceAll(strings.TrimSuffix(string(content), "\n"), "\n", "\n+") + "\n"
		raw := t04.JSON(t, map[string]any{"job": job, "files": files, "diff": diff})
		t04.Write(t, x.work+"/code_changes/"+id+".json", raw)
		t04.Write(t, x.work+"/code_changes/"+id+".files/"+t04.SHA(content), content)
		return &branch.Code{ID: id, SHA256: t04.SHA(raw), Impact: branch.Impact{Scope: "batch", Keys: []string{}}}, "workspace/code_changes/" + id
	}
	bad, conflict := record(data)
	good, sound := record([]byte("# nothing\n"))
	x.send(t, branch.Input{RequestID: "conflict", Scope: "code", Code: bad})
	x.send(t, branch.Input{RequestID: "sound", Scope: "code", Code: good})
	// A program that writes its own text to the table makes that text raw as well.
	itself := x.script(t, "    Path(\"data/notices.csv\").write_bytes(Path(__file__).read_bytes())\n")
	own := x.send(t, branch.Input{RequestID: "own", Scope: "inputs", Replace: []branch.Replace{itself}})
	if v, e := x.PreviewRequest("look-own", own.ID); e != nil || v.Status != "failed" || t04.SHA(t04.Read(t, x.work+"/proposals/"+own.ID+"/previews/1/source/"+replacedTable)) != itself.SHA256 {
		t.Fatal("fixture mismatch", v, e)
	}
	written := "workspace/code_changes/" + own.Code.ID
	q := Request{Profile: Handoff, Study: Study{ID: "t04", Synthetic: true}}
	zip, lean := emit(t, x.runs, x.work, q, "lean")
	for name, b := range lean.members {
		if bytes.Contains(b, []byte(replacedMark)) {
			t.Error("a row is in", name)
		}
	}
	for _, name := range []string{conflict + ".json", conflict + ".files/" + t04.SHA(data), written + ".json", written + ".files/" + itself.SHA256} {
		i := slices.IndexFunc(lean.m.Items, func(it Item) bool { return it.Path == name })
		if i < 0 || lean.m.Items[i].Decision != Withhold || lean.m.Items[i].Reason != ExcludedRaw {
			t.Error(name, i)
		}
	}
	if lean.members[sound+".json"] == nil {
		t.Error("a sound change is not in the handoff")
	}
	target := t.TempDir() + "/lean"
	_, e := Open(zip, target)
	t04.Must(t, e)
	if _, e = Preview(target+"/runs", target+"/workspace", q); e != nil {
		t.Errorf("not handed on: %#v", e)
	}
	q.Settings.IncludeRaw = true
	if _, full := emit(t, x.runs, x.work, q, "full"); full.members[conflict+".json"] == nil {
		t.Error("not in the whole handoff")
	}
}
func proposalOf(t *testing.T, x *replacing, run string) string {
	t.Helper()
	v, e := baseline.OpenVerified(x.runs + "/" + run)
	t04.Must(t, e)
	defer v.Close()
	return v.Record.Derivation.Proposal
}
