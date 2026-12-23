package bundle

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

var (
	proposed      = regexp.MustCompile("^(workspace/proposals/[^/]+)/proposal\\.json$")
	keptFile      = regexp.MustCompile("^(workspace/proposals/[^/]+)/source/replace/[^/]+$")
	contentDigest = regexp.MustCompile("^[0-9a-f]{64}$")
)

// replaced adds the data that a proposal puts in the place of an input to the
// raw inputs. It is raw before any run has read it, wherever a copy lies. Only
// the digests in the proposal decide. A proposal that does not state them
// clearly may stand for any data, so it is an error.
func (c *catalog) replaced(owners map[string]owner) error {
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
		var x struct {
			Scope   string
			Replace []struct {
				Role   string
				SHA256 string
			}
		}
		if json.Unmarshal(f.data, &x) != nil || (x.Scope == "inputs") != (len(x.Replace) > 0) {
			bad[p] = true
			continue
		}
		for _, r := range x.Replace {
			file := m[1] + "/source/replace/" + r.SHA256
			if r.Role != "input" && r.Role != "script" || !contentDigest.MatchString(r.SHA256) || !slices.Contains(kept[m[1]], file) {
				bad[p] = true
				continue
			}
			if b, here := c.files[file]; here && estmodel.SHA(b.data) != r.SHA256 {
				bad[file] = true
			}
			stated[file] = true
			if r.Role == "input" {
				c.inputs[r.SHA256] = true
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
	if len(bad) > 0 {
		return fail(Unclassified, slices.Sorted(maps.Keys(bad))...)
	}
	return nil
}
