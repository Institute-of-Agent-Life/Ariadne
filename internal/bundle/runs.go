package bundle

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// receipts maps each run to the digests of run.json that its receipts state.
func receipts(runs *os.Root) (map[string][]string, error) {
	out := map[string][]string{}
	b, e := storage.Read(runs, "RECEIPTS.jsonl")
	if errors.Is(e, fs.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	for line := range strings.Lines(string(b)) {
		var x struct {
			Type   string
			Run    string `json:"run_id"`
			Digest string `json:"run_json_sha256"`
		}
		if json.Unmarshal([]byte(line), &x) == nil && x.Type == "run" {
			out[x.Run] = append(out[x.Run], x.Digest)
		}
	}
	return out, nil
}

// identify finds the study of a run without verifying the rest of it. It reads
// only run.json, manifest.json and the one declaration. A nil study means that
// the run never declared one. An error means that these files, or the receipt,
// contradict each other, so the run may belong to any study.
func identify(runs *os.Root, id string, sealed map[string][]string) (*lineage.Declaration, error) {
	damaged := fail(Invalid, "runs/"+id)
	body, e := storage.Read(runs, id+"/run.json")
	if errors.Is(e, fs.ErrNotExist) && sealed[id] == nil {
		return nil, nil
	}
	var r baseline.Record
	if e != nil || json.Unmarshal(body, &r) != nil || r.Schema != "ariadne.run/v1" || r.RunID != id {
		return nil, damaged
	}
	for _, digest := range sealed[id] {
		if digest != estmodel.SHA(body) {
			return nil, damaged
		}
	}
	raw, e := storage.Read(runs, id+"/manifest.json")
	var m baseline.Manifest
	if e != nil || estmodel.SHA(raw) != r.ManifestSHA256 {
		return nil, damaged
	}
	if json.Unmarshal(raw, &m) != nil {
		if r.Status == "refused" {
			return nil, nil
		}
		return nil, damaged
	}
	var out *lineage.Declaration
	for _, f := range m.Files {
		if f.Role != "support" || !strings.HasSuffix(f.Path, ".lineage.json") {
			continue
		}
		p := "evidence/files/" + f.Path
		i := slices.IndexFunc(r.Inventory, func(x baseline.Entry) bool { return x.Path == p })
		if i < 0 && r.Status == "refused" {
			return nil, nil
		}
		b, e := storage.Read(runs, id+"/"+p)
		var d lineage.Declaration
		if out != nil || i < 0 || e != nil {
			return nil, damaged
		}
		// The archive may differ from the manifest only when the run was refused
		// for exactly this file.
		kept := r.Inventory[i].SHA256
		stated := r.Status == "refused" && r.Refusal != nil && r.Refusal.Kind == "hash_mismatch" && slices.Contains(r.Refusal.Paths, f.Path)
		if estmodel.SHA(b) != kept || f.SHA256 != kept && !stated ||
			json.Unmarshal(b, &d) != nil || d.Schema != "ariadne.lineage/v1" || d.Synthetic != m.Synthetic || !storage.ID(d.Study.ID) {
			return nil, damaged
		}
		out = &d
	}
	return out, nil
}

func studyOf(d *lineage.Declaration) Study { return Study{d.Study.ID, d.Synthetic} }

// RunStudy returns the study of a run that passes the full verification.
func RunStudy(runs, id string) (Study, error) {
	if !storage.ID(id) {
		return Study{}, fail(Invalid, "run")
	}
	root, e := os.OpenRoot(runs)
	if e != nil {
		return Study{}, fail(Invalid, "run")
	}
	defer root.Close()
	sealed, e := receipts(root)
	if e != nil {
		return Study{}, fail(Invalid, "run")
	}
	d, e := identify(root, id, sealed)
	if e != nil {
		return Study{}, fail(Invalid, "run")
	}
	v, e := estmodel.Archive(runs, id)
	if e != nil {
		return Study{}, fail(Invalid, "run")
	}
	v.Close()
	if d == nil {
		return Study{}, fail(Unclassified, "lineage")
	}
	return studyOf(d), nil
}

// verify checks a whole archive. Only raw data that an opened handoff lists as
// left out may be absent.
func (c *catalog) verify(runs, id string) (*baseline.VerifiedRun, error) {
	left := map[string]string{}
	for p, it := range c.omitted {
		if rel, ok := strings.CutPrefix(p, "runs/"+id+"/"); ok {
			left[rel] = it.SHA256
		}
	}
	if len(left) == 0 {
		return estmodel.Archive(runs, id)
	}
	v, _, e := baseline.OpenPartial(filepath.Join(runs, id), lent(left, c.put))
	return v, e
}

// identities sorts all runs before any other file is read. Only runs of the
// requested study have to pass the full verification.
func (c *catalog) identities(root *os.Root, runs string) error {
	sealed, e := receipts(root)
	if e != nil {
		return e
	}
	entries, e := storage.List(root, ".")
	if e != nil {
		return e
	}
	for _, id := range slices.Sorted(maps.Keys(sealed)) {
		// Nothing tells which study a lost run belonged to.
		if !slices.ContainsFunc(entries, func(x fs.DirEntry) bool { return x.IsDir() && x.Name() == id }) {
			return fail(Unclassified, "runs/RECEIPTS.jsonl", "runs/"+id)
		}
	}
	for _, x := range entries {
		id := x.Name()
		if !x.IsDir() || storage.Ignore(id) {
			continue
		}
		d, e := identify(root, id, sealed)
		if e != nil {
			return e
		}
		n := c.node(ref{"run", id})
		if d == nil {
			n.owner = unknown
			c.undeclared[id] = true
			continue
		}
		s := studyOf(d)
		n.owner = c.of(s)
		c.keys[s.Key()] |= n.owner
		c.keys[s.ID] |= n.owner
		if n.owner != local {
			continue
		}
		v, e := c.verify(runs, id)
		if e != nil {
			return fail(Invalid, "runs/"+id)
		}
		c.found = true
		if v.Record.Status != "refused" {
			c.runs[id] = v.Record
			c.decl[id] = d
		}
		// These are the digests of the archived bytes. A refused run may hold a
		// changed input that its manifest lists under another digest.
		for _, f := range v.Record.Files {
			switch f.Role {
			case "input":
				c.inputs[f.SHA256] = true
			case "script":
				c.scripts[f.SHA256] = true
			}
		}
		v.Close()
	}
	return nil
}
