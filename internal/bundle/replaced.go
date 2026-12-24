package bundle

import (
	"io/fs"
	"maps"
	"regexp"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var (
	proposed = regexp.MustCompile("^(workspace/proposals/([^/]+))/proposal\\.json$")
	keptFile = regexp.MustCompile("^(workspace/proposals/[^/]+)/source/replace/[^/]+$")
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
		if !c.raw.proposal(x) {
			bad[p] = true
			continue
		}
		if len(x.Replace) == 0 {
			continue
		}
		if q.Profile == Handoff {
			if piece, e := x.CheckCode(c.open); e != nil && c.omitted["workspace/"+piece].Path == "" {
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
		if c.raw.placed(p) {
			c.raw.saw(estmodel.SHA(f.data))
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
