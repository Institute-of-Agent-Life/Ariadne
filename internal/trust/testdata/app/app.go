// Package app archives real runs of the synthetic P07 study for the tests of the
// packages that take runs as evidence.
package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	versionfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var Study = refs.Study{ID: "p07-app", Synthetic: true}

func Must(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

// Case is a manifest of the study with changes: other values of flags, other
// contents of files, and what Edit does to the rest of it.
type Case struct {
	Manifest string
	Flags    map[string]string
	Files    map[string]func([]byte) []byte
	Edit     func(manifest map[string]any)
	Real     bool // the study that is not synthetic and has the same id
	Failed   bool
	Refused  bool // a file is not the one that the manifest names, so nothing ran
}

// Swap replaces a text that is there.
func Swap(old, next string) func([]byte) []byte {
	return func(b []byte) []byte {
		if !bytes.Contains(b, []byte(old)) {
			panic("no such text: " + old)
		}
		return bytes.ReplaceAll(b, []byte(old), []byte(next))
	}
}

// Negated turns the outcome around, and with it every estimate.
func Negated(b []byte) []byte {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i, line := range lines[1:] {
		f := strings.Split(line, ",")
		if y, ok := strings.CutPrefix(f[3], "-"); ok {
			f[3] = y
		} else {
			f[3] = "-" + f[3]
		}
		lines[i+1] = strings.Join(f, ",")
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// readable changes two things that the core does not take yet. The reader of the
// reports does not know the flag for group checks, so the model does without it,
// while the script goes on accepting it. And a comparison refuses a run whose frame
// has a declared column that the run does not use.
func readable(name string, b []byte) []byte {
	const flag = "--groupcheck"
	switch name {
	case "scripts/pipeline.py":
		b = Swap(`MODEL["flags"].items()`, `{**MODEL["flags"], "`+flag+`": ["main"]}.items()`)(b)
		return Swap(`write_text(encode(frame))`, `write_text(encode([{k:v for k,v in r.items() if k!="x_dev3" or k in terms} for r in frame]))`)(b)
	case "model.json":
		var model, flags map[string]json.RawMessage
		if json.Unmarshal(b, &model) != nil || json.Unmarshal(model["flags"], &flags) != nil || flags[flag] == nil {
			panic("no flag " + flag)
		}
		delete(flags, flag)
		model["flags"], _ = json.Marshal(flags)
		b, _ = json.Marshal(model)
	}
	return b
}

// Archive runs a case and returns the id of the run.
func Archive(root, runs string, c Case) (id string, err error) {
	src, err := os.MkdirTemp("", "app-source-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(src)
	from := filepath.Join(root, "examples/p07-app")
	raw, err := os.ReadFile(filepath.Join(from, c.Manifest+".manifest.json"))
	if err != nil {
		return "", err
	}
	var m map[string]any
	if err = json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	put := func(name string, edit func([]byte) []byte) (string, error) {
		b, err := os.ReadFile(filepath.Join(from, name))
		if err != nil {
			return "", err
		}
		if edit != nil {
			b = edit(b)
		}
		to := filepath.Join(src, name)
		return versionfs.Hash(b), errors.Join(os.MkdirAll(filepath.Dir(to), 0700), os.WriteFile(to, b, 0600))
	}
	for _, x := range m["files"].([]any) {
		f := x.(map[string]any)
		name := f["path"].(string)
		edit := c.Files[name]
		if c.Real && strings.HasSuffix(name, ".lineage.json") {
			edit = Swap(`"synthetic": true`, `"synthetic": false`)
		}
		if f["sha256"], err = put(name, func(b []byte) []byte {
			if edit != nil {
				b = edit(b)
			}
			return readable(name, b)
		}); err != nil {
			return "", err
		}
	}
	reference := m["reference"].(map[string]any)
	for _, name := range reference["files"].(map[string]any) {
		_, bad := put(name.(string), nil)
		err = errors.Join(err, bad)
	}
	_, bad := put(reference["sample_file"].(string), nil)
	if err = errors.Join(err, bad); err != nil {
		return "", err
	}
	m["synthetic"] = !c.Real
	argv := m["steps"].([]any)[0].(map[string]any)["pipeline"].([]any)[0].([]any)
	for flag, value := range c.Flags {
		i := slices.Index(argv, any(flag))
		if i < 0 {
			return "", errors.New("no flag " + flag)
		}
		argv[i+1] = value
	}
	if c.Edit != nil {
		c.Edit(m)
	}
	file := filepath.Join(src, "case.manifest.json")
	for range 2 { // the digest that is confirmed is one of the manifest itself
		b, err := json.Marshal(m)
		if err = errors.Join(err, os.WriteFile(file, b, 0600)); err != nil {
			return "", err
		}
		if m["confirmation"].(map[string]any)["digest"], err = baseline.Digest(file); err != nil {
			return "", err
		}
	}
	if c.Refused {
		m["files"].([]any)[0].(map[string]any)["sha256"] = strings.Repeat("0", 64)
		b, err := json.Marshal(m)
		if err = errors.Join(err, os.WriteFile(file, b, 0600)); err != nil {
			return "", err
		}
	}
	line, code, err := baseline.Run(file, runs)
	if err != nil || (code != 0) != (c.Failed || c.Refused) {
		return "", errors.Join(err, fmt.Errorf("%s: code %d: %s", c.Manifest, code, line))
	}
	return strings.Fields(line)[1], nil
}

// Set is an archive that is made once. Every test copies the runs it wants.
type Set struct {
	Dir string
	IDs map[string]string
}

func Build(root string, cases map[string]Case) (*Set, error) {
	dir, err := os.MkdirTemp("", "app-archive-")
	if err != nil {
		return nil, err
	}
	s := &Set{dir, map[string]string{}}
	for name, c := range cases {
		id, err := Archive(root, dir, c)
		if err != nil {
			return s, fmt.Errorf("%s: %w", name, err)
		}
		s.IDs[name] = id
	}
	return s, nil
}

// Arrive puts runs of the set into another archive, with their receipts.
func (s *Set) Arrive(t testing.TB, runs string, names ...string) {
	t.Helper()
	ledger, e := os.ReadFile(s.Dir + "/RECEIPTS.jsonl")
	Must(t, e)
	for _, name := range names {
		id := s.IDs[name]
		if id == "" {
			t.Fatal("no run " + name)
		}
		Must(t, os.CopyFS(runs+"/"+id, os.DirFS(s.Dir+"/"+id)))
		f, e := os.OpenFile(runs+"/RECEIPTS.jsonl", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		Must(t, e)
		for line := range bytes.Lines(ledger) {
			if bytes.Contains(line, []byte(`"`+id+`"`)) {
				_, e = f.Write(line)
				Must(t, e)
			}
		}
		Must(t, f.Close())
	}
}

// SHA is the digest of the record of a run.
func SHA(t testing.TB, runs, id string) string {
	t.Helper()
	b, e := os.ReadFile(runs + "/" + id + "/run.json")
	Must(t, e)
	return versionfs.Hash(b)
}

// Quarantine isolates a run the way a dispatcher marks one.
func Quarantine(t testing.TB, work, id string) {
	t.Helper()
	Must(t, os.MkdirAll(work+"/quarantine", 0700))
	Must(t, os.WriteFile(work+"/quarantine/"+id+".json", []byte("{}"), 0600))
}

// Derive proposes the other way of cleaning, authorizes and runs it.
func Derive(t testing.TB, d *branch.Dispatcher, base, request string) *branch.Result {
	t.Helper()
	return Switch(t, d, base, request, "text", "all")
}

// Switch does it from either way of cleaning to the other.
func Switch(t testing.TB, d *branch.Dispatcher, base, request, old, next string) *branch.Result {
	t.Helper()
	p, e := d.Propose(branch.Input{RequestID: request, Base: branch.Base{Run: base}, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: old, New: next}},
		Reason: "合成理由", Label: "合成", Purpose: "核对", CreatedBy: "tester"})
	Must(t, e)
	v, e := d.Preview(p.ID)
	Must(t, e)
	a, e := d.Authorize("tester", "合成授权", []branch.Item{{Proposal: p.ID, Version: v.Version}}, 1)
	Must(t, e)
	r, e := d.Run(branch.Request{Proposal: p.ID, Authorization: a.ID, RequestID: request + "-run", RequestedBy: "tester"})
	Must(t, e)
	if r.Status != "succeeded" {
		t.Fatal(r)
	}
	return r
}

// Tree lists every file below a folder with its digest.
func Tree(t testing.TB, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	Must(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		b, e := os.ReadFile(p)
		out[strings.TrimPrefix(p, dir+"/")] = versionfs.Hash(b)
		return e
	}))
	return out
}
