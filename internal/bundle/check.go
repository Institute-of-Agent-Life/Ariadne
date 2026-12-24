package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/audit"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// Probe is supplied only by a caller that has obtained review of the exact
// command. The caller resolves the executable locally. No archived path runs.
type Probe func(baseline.Probe) (stdout, stderr []byte, err error)

func Open(zip, target string) (*Report, error) {
	if e := place(zip, target, func(string) error { return nil }); e != nil {
		return nil, clean(e)
	}
	return Check(target, nil)
}

// place unpacks a handoff. The workspace directory appears together with the
// file that marks it as received, so at no step is there a workspace in which
// an imported authorization could be used. step runs between two changes.
func place(zip, target string, step func(string) error) error {
	b, e := os.ReadFile(zip)
	if e != nil {
		return fail(Invalid, "zip")
	}
	a, e := unpack(b)
	if e != nil {
		return e
	}
	if a.m.Profile != Handoff {
		return fail(Invalid, "profile")
	}
	const mark = "workspace/relocation.json"
	var origin roots
	if !slices.ContainsFunc(a.m.Items, func(x Item) bool { return x.Path == mark && x.Class == Relocation && x.Decision == Include }) ||
		json.Unmarshal(a.members[mark], &origin) != nil || !filepath.IsAbs(origin.Runs) || !filepath.IsAbs(origin.Workspace) {
		return fail(Invalid, "relocation")
	}
	if e = os.Mkdir(target, 0700); e != nil && !errors.Is(e, fs.ErrExist) {
		return fail(Invalid, "target")
	}
	i, e := os.Lstat(target)
	if e != nil || !i.IsDir() {
		return fail(Invalid, "target")
	}
	r, e := os.OpenRoot(target)
	if e != nil {
		return fail(Invalid, "target")
	}
	defer r.Close()
	entries, e := storage.List(r, ".")
	if e != nil || slices.ContainsFunc(entries, func(v fs.DirEntry) bool { return !strings.HasPrefix(v.Name(), "._") }) {
		return fail(Conflict, "target")
	}
	const staged = ".tmp-workspace"
	todo := []struct {
		name string
		do   func() error
	}{
		{"runs", func() error { return r.Mkdir("runs", 0700) }},
		{"staged", func() error { return r.Mkdir(staged, 0700) }},
		{"mark", func() error { return storage.Atomic(r, staged+"/relocation.json", a.members[mark], false, nil) }},
		{"workspace", func() error { return errors.Join(r.Rename(staged, "workspace"), storage.Sync(r, ".")) }},
	}
	write := func(name string, data []byte) {
		todo = append(todo, struct {
			name string
			do   func() error
		}{name, func() error { return storage.Atomic(r, name, data, false, nil) }})
	}
	for _, it := range a.m.Items {
		if data, ok := a.members[it.Path]; ok && it.Path != mark {
			write(it.Path, data)
		}
	}
	write("bundle.json", storage.JSON(a.m))
	write("gaps.json", storage.JSON(a.gaps))
	for _, x := range todo {
		if e = step(x.name); e != nil {
			return e
		}
		if x.do() != nil {
			return fail(Invalid, "target")
		}
	}
	return nil
}

func manifest(r *os.Root) (*Manifest, error) {
	b, e := storage.Read(r, "bundle.json")
	var m Manifest
	if e != nil || json.Unmarshal(b, &m) != nil || m.Schema != "ariadne.bundle/v1" || m.Profile != Handoff || digest(m.Index) != m.PreviewSHA256 {
		return nil, fail(Invalid, "bundle.json")
	}
	return &m, nil
}

// Relocate maps only paths below one of the original roots, lexically.
func Relocate(target, original string) (string, error) {
	r, e := os.OpenRoot(target)
	if e != nil {
		return "", fail(Invalid, "target")
	}
	defer r.Close()
	b, e := storage.Read(r, "workspace/relocation.json")
	var v roots
	if e != nil || json.Unmarshal(b, &v) != nil || !filepath.IsAbs(original) {
		return "", fail(Invalid, "relocation")
	}
	for k, p := range map[string]string{"runs": v.Runs, "workspace": v.Workspace} {
		if !filepath.IsAbs(p) {
			continue
		}
		rel, e := filepath.Rel(p, original)
		if e == nil && filepath.IsLocal(rel) {
			return filepath.Join(target, k, rel), nil
		}
	}
	return "", fail(Invalid, "relocation")
}

// tableRuns lists the runs that a comparison table names in any row.
func tableRuns(b []byte) []string {
	n, _ := newCatalog(Study{}).references(Comparison, b)
	var out []string
	for _, r := range n.refs {
		if r.kind == "run" && !slices.Contains(out, r.id) {
			out = append(out, r.id)
		}
	}
	slices.Sort(out)
	return out
}

func VerifyTable(runs, work string, b []byte) error {
	var h struct{ Schema, Run string }
	if json.Unmarshal(b, &h) != nil {
		return fail(Invalid, "table")
	}
	var diff []string
	var e error
	switch h.Schema {
	case "ariadne.audit-result/v1":
		if e = specdiff.VerifyDerived(runs, work, h.Run); e == nil {
			var a *audit.Result
			if a, e = audit.Run(runs, h.Run); e == nil {
				var x, y any
				if x, e = contrast.DecodeUnique(b, &audit.Result{}); e == nil {
					y, e = contrast.DecodeUnique(storage.JSON(a), &audit.Result{})
					diff = contrast.JSONDifferences(x, y)
				}
			}
		}
	case "ariadne.contrast/v1":
		diff, e = contrast.Verify(runs, work, b)
	default:
		diff, e = specdiff.Verify(runs, work, b)
	}
	if e != nil || len(diff) > 0 {
		return fail(Invalid, "table")
	}
	return nil
}

func environment(v *baseline.VerifiedRun, probe Probe) bool {
	if probe == nil || len(v.Manifest.EnvProbes) == 0 || len(v.Manifest.EnvProbes) != len(v.Record.EnvProbes) {
		return false
	}
	for i, x := range v.Manifest.EnvProbes {
		rec := v.Record.EnvProbes[i]
		if rec.Name != x.Name || !slices.Equal(rec.Argv, x.Argv) || rec.ExitCode == nil || *rec.ExitCode != 0 || rec.TimedOut {
			return false
		}
		stdout, e := v.Evidence(rec.Stdout)
		if e != nil {
			return false
		}
		stderr, e := v.Evidence(rec.Stderr)
		if e != nil {
			return false
		}
		a, b, e := probe(x)
		if e != nil || !bytes.Equal(stdout, a) || !bytes.Equal(stderr, b) {
			return false
		}
	}
	return true
}

func Check(target string, probe Probe) (*Report, error) {
	r, e := os.OpenRoot(target)
	if e != nil {
		return nil, fail(Invalid, "target")
	}
	defer r.Close()
	m, e := manifest(r)
	if e != nil {
		return nil, e
	}
	rep := &Report{Schema: "ariadne.bundle-check/v1", Study: m.Study, ReadOnly: true, Gaps: []Gap{}}
	b, _ := storage.Read(r, "gaps.json")
	var original []Gap
	json.Unmarshal(b, &original)
	damaged := map[string]bool{}
	for _, g := range original {
		if g.Kind == Tampered {
			damaged[g.Path] = true
		}
	}
	runs, work := filepath.Join(target, "runs"), filepath.Join(target, "workspace")
	c := newCatalog(m.Study)
	bad, shared, isolated := map[string]bool{}, map[string]bool{}, map[string]bool{}
	raw := map[string]map[string]string{} // what is withheld of each run
	altered := map[string]bool{}          // runs with content that is not on the list
	all := false
	var ids []string
	for _, it := range m.Items {
		data, e := storage.Read(r, it.Path)
		var k GapKind
		switch {
		case it.Decision == Withhold && errors.Is(e, fs.ErrNotExist):
			k = Withheld
		case errors.Is(e, fs.ErrNotExist) && !damaged[it.Path]:
			k = Missing
		case e != nil || estmodel.SHA(data) != it.SHA256 || it.Decision != Include:
			k = Tampered
		}
		f := classify(it.Path, data)
		if strings.HasPrefix(it.Path, "runs/"+f.id+"/") && k == Tampered && (e != nil || estmodel.SHA(data) != it.SHA256) {
			altered[f.id] = true
		}
		if k != "" {
			rep.Gaps = append(rep.Gaps, Gap{it.Path, k, it.SHA256})
		} else {
			c.files[it.Path] = f
		}
		if it.Reason == Shared && f.via == "auth" {
			shared[f.id] = true
		}
		if f.via == "run" && it.Reason != Undeclared {
			rel := strings.TrimPrefix(it.Path, "runs/"+f.id+"/")
			switch {
			case it.Class == Quarantine:
				isolated[f.id] = true
			case rel == "run.json":
				ids = append(ids, f.id)
			case it.Reason == ExcludedRaw:
				if raw[f.id] == nil {
					raw[f.id] = map[string]string{}
				}
				raw[f.id][rel] = it.SHA256
			}
		}
		if f.via == "table" {
			if k != "" {
				all = true
				continue
			}
			if VerifyTable(runs, work, data) != nil {
				named := tableRuns(data)
				all = all || len(named) == 0
				for _, id := range named {
					bad[id] = true
				}
			}
		}
	}
	if log, ok := c.files[journal]; ok {
		if index, ok := c.files[journalIndex]; ok {
			if _, _, ok := sparse(log.data, index.data); !ok {
				rep.Gaps = append(rep.Gaps, Gap{journalIndex, Tampered, estmodel.SHA(index.data)})
			}
		}
	}
	root, e := r.OpenRoot("runs")
	if e != nil {
		return nil, fail(Invalid, "runs")
	}
	defer root.Close()
	sealed, _ := receipts(root)
	put := map[string]bool{}
	if d, e := branch.Open(runs, work); e == nil {
		put = replacements(d, m.Items)
		d.Close()
	}
	for _, id := range ids {
		x := RunCheck{Run: id, Issues: []Issue{}}
		isShared, gap := false, false
		issue := func(l Level, reason Reason, fix string) { x.Issues = append(x.Issues, Issue{l, reason, fix}) }
		var v *baseline.VerifiedRun
		var absent []string
		e := error(fail(Invalid, "runs/"+id))
		if !altered[id] {
			v, absent, e = baseline.OpenPartial(filepath.Join(runs, id), lent(raw[id], put))
		}
		if e == nil {
			x.OriginRoot = v.Record.Root
			if deriv := v.Record.Derivation; deriv != nil {
				isShared = shared[deriv.Authorization]
			}
			d, err := identify(root, id, sealed)
			x.Readable = err == nil && d != nil && studyOf(d) == m.Study
			// A record that this run came from and that was altered or lost
			// takes away the proof, also when it only marked the run as isolated.
			on := c.depends(id)
			for _, g := range rep.Gaps {
				if f := classify(g.Path, nil); g.Kind != Withheld && on[f.member(g.Path)] {
					gap = true
				}
			}
			x.Recheckable = x.Readable && v.Record.Status != "refused" && len(absent) == 0 && !isShared && !gap && !isolated[id] && !all && !bad[id] && specdiff.VerifyDerived(runs, work, id) == nil
			if x.Recheckable {
				for _, f := range v.Manifest.Files {
					if f.Role == "support" && f.Path == "audit.json" {
						_, e = audit.Run(runs, id)
						if e != nil {
							x.Recheckable = false
						}
						break
					}
				}
			}
			x.Rerunnable = x.Recheckable && v.Record.Status == "succeeded"
			for _, f := range v.Manifest.Files {
				if x.Rerunnable && (f.Role == "input" || f.Role == "script") {
					if _, e = estmodel.File(v, f.Role, f.Path); e != nil {
						x.Rerunnable = false
					}
				}
			}
			if x.Rerunnable && probe != nil {
				x.EnvOK = environment(v, probe)
				if !x.EnvOK {
					issue(Rerunnable, ProbeFailed, "安裝與探針輸出一致的環境")
				}
			}
			v.Close()
		}
		if !x.Readable {
			fix := "補齊運行封存與回執"
			for _, g := range rep.Gaps {
				if strings.HasPrefix(g.Path, "runs/"+id+"/") {
					fix = "提供原件 sha256 " + g.SHA256
					break
				}
			}
			issue(Readable, Incomplete, fix)
		}
		if !x.Recheckable {
			switch {
			case isShared:
				issue(Recheckable, Shared, "先為本研究另作單獨授權")
			case len(absent) > 0:
				issue(Recheckable, ExcludedRaw, "補齊沒有納入的輸入原件")
			case isolated[id]:
				issue(Recheckable, Isolated, "先由研究者處理隔離原因")
			case bad[id] || all:
				issue(Recheckable, Unavailable, "核對表、提案預覽、授權與工作回執")
			default:
				issue(Recheckable, Unverified, "核對表、提案預覽、授權與工作回執")
			}
		}
		if !x.Rerunnable {
			issue(Rerunnable, Incomplete, "在新工作區補齊腳本與輸入並重新授權")
		}
		rep.Runs = append(rep.Runs, x)
	}
	if len(ids) == 0 {
		return nil, fail(Empty, "runs")
	}
	return rep, nil
}
