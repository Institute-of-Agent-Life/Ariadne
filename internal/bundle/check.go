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
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// Probe is supplied only by a caller that has obtained review of the exact
// command. The caller resolves the executable locally. No archived path runs.
type Probe func(baseline.Probe) (stdout, stderr []byte, err error)

func Open(zip, target string) (*Report, error) {
	b, e := os.ReadFile(zip)
	if e != nil {
		return nil, fail(Invalid, "zip")
	}
	a, e := unpack(b)
	if e != nil {
		return nil, clean(e)
	}
	if a.m.Profile != Handoff {
		return nil, fail(Invalid, "profile")
	}
	if e = os.Mkdir(target, 0700); e != nil && !errors.Is(e, fs.ErrExist) {
		return nil, fail(Invalid, "target")
	}
	i, e := os.Lstat(target)
	if e != nil || !i.IsDir() {
		return nil, fail(Invalid, "target")
	}
	r, e := os.OpenRoot(target)
	if e != nil {
		return nil, fail(Invalid, "target")
	}
	defer r.Close()
	entries, e := storage.List(r, ".")
	if e != nil || slices.ContainsFunc(entries, func(v fs.DirEntry) bool { return !strings.HasPrefix(v.Name(), "._") }) {
		return nil, fail(Conflict, "target")
	}
	for _, name := range []string{"runs", "workspace"} {
		if r.Mkdir(name, 0700) != nil {
			return nil, fail(Invalid, "target")
		}
	}
	for _, it := range a.m.Items {
		if data, ok := a.members[it.Path]; ok {
			if e = storage.Atomic(r, it.Path, data, false, nil); e != nil {
				return nil, fail(Invalid, "target")
			}
		}
	}
	if storage.Atomic(r, "bundle.json", storage.JSON(a.m), false, nil) != nil || storage.Atomic(r, "gaps.json", storage.JSON(a.gaps), false, nil) != nil {
		return nil, fail(Invalid, "target")
	}
	return Check(target, nil)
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

func VerifyTable(runs, work string, b []byte) error {
	var h tableMeta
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
	b, e := storage.Read(r, "bundle.json")
	var m Manifest
	if e != nil || json.Unmarshal(b, &m) != nil || m.Schema != "ariadne.bundle/v1" || m.Profile != Handoff || digest(m.Index) != m.PreviewSHA256 {
		return nil, fail(Invalid, "bundle.json")
	}
	rep := &Report{Schema: "ariadne.bundle-check/v1", Study: m.Study, ReadOnly: true, Gaps: []Gap{}}
	b, _ = storage.Read(r, "gaps.json")
	var original []Gap
	json.Unmarshal(b, &original)
	damaged := map[string]bool{}
	for _, g := range original {
		if g.Kind == Tampered {
			damaged[g.Path] = true
		}
	}
	runs, work := filepath.Join(target, "runs"), filepath.Join(target, "workspace")
	bad := map[string]bool{}
	shared := map[string]bool{}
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
		if k != "" {
			rep.Gaps = append(rep.Gaps, Gap{it.Path, k, it.SHA256})
		}
		f := classify(it.Path, data)
		if it.Reason == Shared && f.via == "auth" {
			shared[f.id] = true
		}
		if f.via == "run" && it.Path == "runs/"+f.id+"/run.json" {
			ids = append(ids, f.id)
		}
		if f.via == "table" {
			if k != "" {
				all = true
				continue
			}
			if VerifyTable(runs, work, data) != nil {
				var h tableMeta
				if json.Unmarshal(data, &h) != nil || h.Run == "" && len(h.Evidence)+len(h.Rows) == 0 {
					all = true
				}
				bad[h.Run] = true
				for _, x := range append(h.Rows, h.Evidence...) {
					bad[x.Run] = true
				}
			}
		}
	}
	for _, id := range ids {
		x := RunCheck{Run: id, Issues: []Issue{}}
		isShared := false
		issue := func(l Level, reason Reason, fix string) { x.Issues = append(x.Issues, Issue{l, reason, fix}) }
		v, e := estmodel.Archive(runs, id)
		if e == nil {
			x.OriginRoot = v.Record.Root
			if deriv := v.Record.Derivation; deriv != nil {
				isShared = shared[deriv.Authorization]
			}
			d, err := declaration(v)
			x.Readable = err == nil && d.Study.ID == m.Study.ID && d.Synthetic == m.Study.Synthetic
			x.Recheckable = x.Readable && !isShared && !all && !bad[id] && specdiff.VerifyDerived(runs, work, id) == nil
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
				if f.Role == "input" || f.Role == "script" {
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
			why := Unverified
			if bad[id] || all {
				why = Unavailable
			}
			if isShared {
				issue(Recheckable, Shared, "先為本研究另作單獨授權")
			} else {
				issue(Recheckable, why, "核對表、提案預覽、授權與工作回執")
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

// EventDigest retains sequence numbers even when intervening events belong
// to other studies. SHA256 includes the original journal newline.
type EventDigest struct {
	Seq    int64  `json:"seq"`
	SHA256 string `json:"sha256"`
}

func Changes(runs, work string, s Study, after, until int64) ([]EventDigest, error) {
	if after < 0 || until < after {
		return nil, fail(Invalid, "seq")
	}
	c, e := scan(runs, work, s, true)
	if e != nil {
		return nil, clean(e)
	}
	b, index, e := c.lines(c.files["workspace/events.jsonl"])
	if e != nil {
		return nil, clean(e)
	}
	out := []EventDigest{}
	for i, line := range bytes.SplitAfter(b, []byte("\n")) {
		if i < len(index) && index[i] > after && index[i] <= until {
			out = append(out, EventDigest{index[i], estmodel.SHA(line)})
		}
	}
	return out, nil
}
