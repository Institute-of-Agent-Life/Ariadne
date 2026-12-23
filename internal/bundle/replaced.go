package bundle

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var (
	proposed = regexp.MustCompile("^(workspace/proposals/([^/]+))/proposal\\.json$")
	keptFile = regexp.MustCompile("^(workspace/proposals/[^/]+)/source/replace/[^/]+$")
	// executed are the places where a proposal lays out the files of its run.
	executed = regexp.MustCompile("^(workspace/proposals/[^/]+)/(?:source/[0-9a-f]{64}|previews/[^/]+/source)/(.+)$")
)

// replaced adds the data that a proposal puts in the place of an input to the
// raw inputs. It is raw before any run has read it, wherever a copy lies. Only
// the digests in the proposal decide. A proposal that does not state them
// clearly may stand for any data, so it is an error.
//
// A program can also have changed the copy that it was given, and no digest tells
// that. So whatever lies in the place of an input is raw, for every proposal.
func (c *catalog) replaced(owners map[string]owner) error {
	kept, stated := map[string][]string{}, map[string]bool{}
	bad := map[string]bool{}
	inputs := map[string]map[string]bool{} // of the run of each proposal
	for p := range c.files {
		if m := keptFile.FindStringSubmatch(p); m != nil && owners[p] != foreign {
			kept[m[1]] = append(kept[m[1]], p)
		}
	}
	for p := range c.omitted {
		if m := keptFile.FindStringSubmatch(p); m != nil {
			kept[m[1]] = append(kept[m[1]], p)
		}
	}
	for p, f := range c.files {
		m := proposed.FindStringSubmatch(p)
		if m == nil || owners[p] == foreign {
			continue
		}
		var x branch.Proposal
		if json.Unmarshal(f.data, &x) != nil {
			bad[p] = true
			continue
		}
		at := map[string]bool{}
		inputs[m[1]] = at
		for _, f := range c.runs[x.Base.Run].Files {
			if f.Role == "input" {
				at[strings.ToLower(f.Path)] = true
			}
		}
		if x.Scope != "inputs" && len(x.Replace) == 0 && len(kept[m[1]]) == 0 {
			continue
		}
		y, e := branch.ParseReplacing(f.data, m[2], refs.Study{ID: c.study.ID, Synthetic: c.study.Synthetic})
		if e != nil {
			bad[p] = true
			continue
		}
		for _, r := range y.Replace {
			file := m[1] + "/source/replace/" + r.SHA256
			if !slices.Contains(kept[m[1]], file) {
				bad[p] = true
				continue
			}
			if b, here := c.files[file]; here && estmodel.SHA(b.data) != r.SHA256 {
				bad[file] = true
			}
			stated[file] = true
			if r.Role == "input" {
				c.inputs[r.SHA256] = true
				at[strings.ToLower(r.Path)] = true
			}
		}
	}
	for _, files := range kept {
		for _, p := range files {
			if !stated[p] {
				bad[p] = true
			}
		}
	}
	for p := range c.files {
		if m := executed.FindStringSubmatch(p); m != nil && inputs[m[1]][strings.ToLower(m[2])] {
			c.placed[p] = true
		}
	}
	if len(bad) > 0 {
		return fail(Unclassified, slices.Sorted(maps.Keys(bad))...)
	}
	return nil
}

// replacements are the digests of the data that the proposals of a workspace put in.
func replacements(d *branch.Dispatcher) map[string]bool {
	out := map[string]bool{}
	entries, _ := storage.List(d.Workspace(), "proposals")
	for _, x := range entries {
		p, e := d.Proposal(x.Name())
		if e != nil {
			continue
		}
		for _, r := range p.Replace {
			if r.Role == "input" {
				out[r.SHA256] = true
			}
		}
	}
	return out
}

// lent returns the files that a run may lack in a handoff because they are raw:
// its inputs, and any other file that a proposal of the same handoff puts in the
// place of an input. listed are all that the handoff says it left out.
func lent(listed map[string]string, put map[string]bool) map[string]string {
	out := map[string]string{}
	for p, digest := range listed {
		if strings.HasPrefix(p, "evidence/files/") || put[digest] {
			out[p] = digest
		}
	}
	return out
}
