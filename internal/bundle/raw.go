package bundle

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

// executed are the places where a proposal lays out the files of its run.
var executed = regexp.MustCompile("^(workspace/proposals/[^/]+)/(?:source/[0-9a-f]{64}|previews/[^/]+/source)/(.+)$")

// rawData tells the data of a study from everything else. Whoever makes a handoff and
// whoever opens it fill it from the same records, so both know the same digests.
type rawData struct {
	inputs map[string]bool            // digests of content
	runs   map[string]registered      // what each run registers
	places map[string]map[string]bool // where each proposal lays out an input, in lower case
}
type registered struct {
	sha    string
	inputs []string
}

func newRawData() rawData {
	return rawData{map[string]bool{}, map[string]registered{}, map[string]map[string]bool{}}
}

// saw adds content that lay in the place of an input. Any empty file would be a
// copy of an empty one.
func (r rawData) saw(digest string) {
	if digest != "" && digest != estmodel.SHA(nil) {
		r.inputs[digest] = true
	}
}

// run adds the inputs that a run registers and whatever it saw in their places. A
// refused run may hold another content than its manifest lists.
func (r rawData) run(runs *os.Root, id string) error {
	body, e := storage.Read(runs, id+"/run.json")
	if e != nil {
		return e
	}
	raw, e := storage.Read(runs, id+"/manifest.json")
	if e != nil {
		return e
	}
	var x baseline.Record
	var m baseline.Manifest
	if json.Unmarshal(body, &x) != nil || json.Unmarshal(raw, &m) != nil && x.Status != "refused" {
		return fail(Invalid, "runs/"+id)
	}
	at := registered{sha: estmodel.SHA(body)}
	for _, f := range m.Files {
		if f.Role == "input" {
			r.saw(f.SHA256)
			at.inputs = append(at.inputs, f.Path)
		}
	}
	for _, f := range x.Files {
		if f.Role == "input" {
			r.inputs[f.SHA256] = true
			at.inputs = append(at.inputs, f.Path)
		}
	}
	seen := [][]baseline.Change{x.OriginalsUnchanged, x.EvidenceChanged}
	for _, step := range x.Steps {
		seen = append(seen, step.Before, step.After)
	}
	for _, c := range slices.Concat(seen...) {
		if slices.Contains(at.inputs, strings.TrimPrefix(c.Path, "evidence/files/")) {
			r.saw(c.BeforeSHA256)
			r.saw(c.AfterSHA256)
		}
	}
	r.runs[id] = at
	return nil
}

// proposal adds what is put in the place of an input, and those places. It reports
// whether the run that the proposal starts from is known.
func (r rawData) proposal(p *branch.Proposal) bool {
	base, ok := r.runs[p.Base.Run]
	if !ok || base.sha != p.Base.RunSHA256 {
		return false
	}
	at := map[string]bool{}
	for _, name := range base.inputs {
		at[strings.ToLower(name)] = true
	}
	for _, x := range p.Replace {
		if x.Role == "input" {
			r.inputs[x.SHA256] = true
			at[strings.ToLower(x.Path)] = true
		}
	}
	r.places["workspace/proposals/"+p.ID] = at
	return true
}

// placed reports whether a file lies in the place of an input. A program can have
// changed the copy that it was given, and only the place tells that.
func (r rawData) placed(name string) bool {
	m := executed.FindStringSubmatch(name)
	return m != nil && r.places[m[1]][strings.ToLower(m[2])]
}

// repeats reports whether a record holds the whole content of raw data within it: as
// one of its texts, or in the listed differences of a changed script.
func (r rawData) repeats(f source) bool {
	if f.via == "change" {
		var x struct {
			Files []struct {
				Before string `json:"before_sha256"`
				After  string `json:"after_sha256"`
			} `json:"files"`
		}
		json.Unmarshal(f.data, &x)
		for _, file := range x.Files {
			if r.inputs[file.Before] || r.inputs[file.After] {
				return true
			}
		}
	}
	return r.within(f.data)
}

func (r rawData) within(data []byte) bool {
	var visit func(any) bool
	visit = func(v any) bool {
		switch x := v.(type) {
		case string:
			if len(x) < 16 && !strings.Contains(x, "\n") {
				return false // a word is no copy of a file
			}
			return r.inputs[estmodel.SHA([]byte(x))] || strings.ContainsAny(x[:1], "{[") && r.within([]byte(x))
		case []any:
			return slices.ContainsFunc(x, visit)
		case object:
			for _, item := range x {
				if visit(item) {
					return true
				}
			}
		}
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var v any
		if dec.Decode(&v) != nil {
			return false
		}
		if visit(v) {
			return true
		}
	}
}

// received is what the records of a handoff tell about its raw data. Of the files
// that it left out, only one in the place of an input tells more.
func (r rawData) received(d *branch.Dispatcher, runs string, items []Item) error {
	root, e := os.OpenRoot(runs)
	if e != nil {
		return e
	}
	defer root.Close()
	sealed, e := receipts(root)
	if e != nil {
		return e
	}
	for _, it := range items {
		id, file, _ := strings.Cut(strings.TrimPrefix(it.Path, "runs/"), "/")
		if it.Path != "runs/"+id+"/run.json" || file != "run.json" {
			continue
		}
		// A damaged run shows when it is opened. It tells nothing here.
		if _, e := identify(root, id, sealed); e == nil {
			r.run(root, id)
		}
	}
	entries, _ := storage.List(d.Workspace(), "proposals")
	for _, x := range entries {
		if p, e := d.Proposal(x.Name()); e == nil {
			r.proposal(p)
		}
	}
	for _, it := range items {
		if it.Decision == Withhold && it.Reason == ExcludedRaw && r.placed(it.Path) {
			r.saw(it.SHA256)
		}
	}
	return nil
}

// lent returns the files that a run may lack in a handoff because they are raw.
// listed are all that the handoff says it left out for that reason.
func (r rawData) lent(listed map[string]string) map[string]string {
	out := map[string]string{}
	for p, digest := range listed {
		if r.inputs[digest] {
			out[p] = digest
		}
	}
	return out
}

func (r rawData) open(runs, id string, listed map[string]string) (*baseline.VerifiedRun, []string, error) {
	return baseline.OpenPartial(filepath.Join(runs, id), r.lent(listed))
}
