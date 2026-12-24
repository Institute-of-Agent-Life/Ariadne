package bundle

import (
	"io/fs"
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
// raw inputs. It is raw before any run has read it, wherever a copy lies. Every
// proposal is read strictly before it counts as one that replaces nothing. One
// that does not state its content clearly may stand for any data, so it is an
// error.
//
// A program can also have changed the copy that it was given, and only the place
// tells that. So whatever lies in the place of an input is raw, for every
// proposal, and so is a copy of it.
func (c *catalog) replaced(owners map[string]owner, q Request) error {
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
		if owners[p] == local|foreign && !q.Settings.ExcludeShared {
			delete(kept, m[1]) // the export is refused for that
			continue
		}
		x, e := branch.ParseProposal(f.data, m[2], refs.Study{ID: c.study.ID, Synthetic: c.study.Synthetic})
		if e != nil {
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
		if len(x.Replace) == 0 {
			continue
		}
		if q.Profile == Handoff {
			if piece, e := x.CheckCode(c.open); e != nil {
				bad["workspace/"+piece] = true
			}
		}
		for _, r := range x.Replace {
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
	for p, f := range c.files {
		if m := executed.FindStringSubmatch(p); m != nil && inputs[m[1]][strings.ToLower(m[2])] {
			c.placed[p] = true
			if len(f.data) > 0 { // any empty file would be a copy
				c.inputs[estmodel.SHA(f.data)] = true
			}
		}
	}
	if len(bad) > 0 {
		return fail(Unclassified, slices.Sorted(maps.Keys(bad))...)
	}
	return nil
}

func (c *catalog) open(name string) ([]byte, error) {
	f, ok := c.files["workspace/"+name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return f.data, nil
}

// replacements are the digests of the data that the proposals of a handoff put in
// the place of an input, and of what the handoff says lay in such a place later.
func replacements(d *branch.Dispatcher, items []Item) map[string]bool {
	out, lay := map[string]bool{}, map[string][]string{}
	for _, it := range items {
		if m := executed.FindStringSubmatch(it.Path); m != nil && it.Decision == Withhold && it.Reason == ExcludedRaw {
			lay[m[1]] = append(lay[m[1]], it.SHA256)
		}
	}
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
		for _, sha := range lay["workspace/proposals/"+p.ID] {
			out[sha] = true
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
