package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type rule struct {
	pattern     *regexp.Regexp
	class       Class
	via, schema string
}

func at(pattern string, c Class, via string, schema ...string) rule {
	s := ""
	if len(schema) > 0 {
		s = "ariadne." + schema[0] + "/v1"
	}
	return rule{regexp.MustCompile("^" + pattern + "$"), c, via, s}
}

// All source positions and their ownership edges live here. Patterns are
// relative to the two trusted roots. $1 identifies the parent resource.
var sources = []rule{
	at(`runs/RECEIPTS\.jsonl`, Receipt, "lines"),
	at(`runs/([^/]+)/.+`, Archive, "run"),
	at(`workspace/dispatch\.lock`, Control, "skip"),
	at(`workspace/core\.(lock|json|token|log)`, Control, "skip"),
	at(`workspace/jobs/\.(dirty|registering)`, Job, "busy"),
	at(`workspace/active/([^/]+)`, Control, "job"),
	at(`workspace/selections/([^/]+)/selection\.json`, Selection, "selection", "selection"),
	at(`workspace/judgments/([^/]+)/v[0-9]+\.json`, Judgment, "judgment", "judgment"),
	at(`workspace/proposals/([^/]+)/proposal\.json`, Proposal, "proposal", "proposal"),
	at(`workspace/proposals/([^/]+)/source/.+`, Proposal, "proposal"),
	at(`workspace/proposals/([^/]+)/previews/[0-9]+/preview\.json`, PreviewFile, "proposal", "preview"),
	at(`workspace/proposals/([^/]+)/(previews|http-previews)/.+`, PreviewFile, "proposal"),
	at(`workspace/code_changes/([^/.]+)(?:\.json|\.files/[^/]+)`, Proposal, "change"),
	at(`workspace/preview-claims/[^/]+\.json`, Registration, "binding"),
	at(`workspace/requests/([^/]+)\.json`, Registration, "request"),
	at(`workspace/http-requests/([^/]+)/[^/]+\.json`, Registration, "http"),
	at(`workspace/authorizations/([^/]+)/authorization\.json`, Authorization, "auth", "authorization"),
	at(`workspace/authorizations/([^/]+)/uses/[0-9]+/[^/]+\.json`, Authorization, "auth"),
	at(`workspace/ledger/([^/]+)\.jsonl`, Ledger, "request"),
	at(`workspace/void/[^/]+\.json`, Ledger, "binding"),
	at(`workspace/sweeps/([^/]+)/sweep\.json`, Sweep, "sweep", "sweep"),
	at(`workspace/sweeps/([^/]+)/(requests/[^/]+|summary-[^/]+)\.json`, Sweep, "sweep"),
	at(`workspace/adoptions/([^/]+)\.json`, Adoption, "adoption", "adoption"),
	at(`workspace/quarantine/([^/]+)\.json`, Quarantine, "run"),
	at(`workspace/refusals\.jsonl`, Refusal, "lines"),
	at(`workspace/jobs/([^/]+)/job\.json`, Job, "job", "job"),
	at(`workspace/jobs/([^/]+)/(receipt\.json|stages\.jsonl|started|commitment\.json)`, Job, "job"),
	at(`workspace/jobs/([^/]+)/(grant\.json|pending-nonce\.json|[^/]+\.lock)`, Control, "job"),
	at(`workspace/tasks/([^/]+)/(task\.json|steps/[^/]+|inputs/.+|turns/.+)`, Task, "task"),
	at(`workspace/tasks/([^/]+)/pending/.+`, Pending, "task"),
	at(`workspace/pending/([^/]+)\.json`, Pending, "job"),
	at(`workspace/events\.jsonl`, Event, "lines"),
	at(`workspace/decisions/([^/]+)\.json`, DecisionFile, "decision", "decision"),
	at(`workspace/decisions/intents/([^/]+)\.json`, DecisionFile, "intent"),
	at(`workspace/sessions/([^/]+)/pending\.json`, Session, "pending"),
	at(`workspace/sessions/([^/]+)/session\.lock`, Control, "folder"),
	at(`workspace/sessions/([^/]+)/(activity\.jsonl|breakpoints/[^/]+/(v[0-9]+|conflicts/[0-9]+)\.json)`, Session, "folder"),
	at(`workspace/notes/([^/]+)/[^/]+/[^/]+/(v[0-9]+|conflicts/[^/]+)\.json`, Note, "folder"),
	at(`workspace/mainline/([^/]+)/v[0-9]+\.json`, Mainline, "folder"),
	at(`workspace/discussions/requests/[^/]+\.json`, Discussion, "study", "discussion-message"),
	at(`workspace/discussions/([^/]+)/messages/[^/]+\.json`, Discussion, "task", "discussion-message"),
	at(`workspace/discussions/([^/]+)/materials/v[0-9]+\.json`, Discussion, "task", "materials"),
	at(`workspace/core-requests/.+`, Registration, "private"), // an answer can repeat the policy or the budget
	at(`workspace/discussion-releases/.+`, Discussion, "study"),
	at(`workspace/comparisons/[^/]+\.lock`, Control, "skip"),
	at(`workspace/comparisons/([^/]+)\.saving\.json`, Comparison, "saving"),
	at(`workspace/comparisons/([^/]+)\.saved\.json`, Comparison, "saved", "comparison-save"),
	at(`workspace/comparisons/([^/]+)\.json`, Comparison, "table"),
	at(`workspace/policy/latest\.json`, Control, "skip"), // it names every study
	at(`workspace/policy/([^/]+)/v[0-9]+\.json`, Policy, "folder"),
	at(`workspace/policy/.+`, Policy, "private"),
	at(`workspace/egress/.+`, Egress, "private"),
	at(`workspace/budget/.+`, Budget, "private"),
	at(`workspace/trials/([^/]+)/.+`, Trial, "key"),
}

type source struct {
	rule
	id   string
	data []byte
}
type catalog struct {
	study      Study
	files      map[string]source
	aside      map[string]source // the notes of other studies, which a shared decision may quote
	unsaid     []byte            // lines that a log goes without, though they are about this study
	nodes      map[ref]*node
	found      bool // whether the study has any run
	undeclared map[string]bool
	runs       map[string]baseline.Record
	decl       map[string]*lineage.Declaration
	raw        rawData
	scripts    map[string]bool
	busy       []string
	imported   bool               // whether the workspace is an opened handoff
	omitted    map[string]Item    // raw data that this handoff was made without
	told       *decision.Mainline // what applies without a choice
}

func newCatalog(s Study) *catalog {
	return &catalog{study: s, files: map[string]source{}, aside: map[string]source{}, nodes: map[ref]*node{}, undeclared: map[string]bool{},
		runs: map[string]baseline.Record{}, decl: map[string]*lineage.Declaration{}, raw: newRawData(), scripts: map[string]bool{}}
}

func classify(name string, data []byte) source {
	for _, r := range sources {
		if m := r.pattern.FindStringSubmatch(name); m != nil {
			id := ""
			if len(m) > 1 {
				id = m[1]
			}
			if r.schema != "" {
				var x struct{ Schema string }
				if json.Unmarshal(data, &x) != nil || x.Schema != r.schema {
					r.class = Unknown
				}
			}
			return source{r, id, data}
		}
	}
	return source{rule: rule{class: Unknown}, data: data}
}

func (c *catalog) collect(root *os.Root, prefix string, eventsOnly bool) error {
	return fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if storage.Ignore(d.Name()) || prefix == "workspace" && p == "bundles" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			// A run of another study is not read any further.
			if n := c.nodes[ref{"run", p}]; prefix == "runs" && n != nil && n.owner == foreign {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return fail(Invalid, "entry")
		}
		name := prefix + "/" + p
		if eventsOnly {
			f := classify(name, nil)
			switch {
			case f.class == Event, f.via == "selection", f.via == "judgment", f.via == "sweep" && f.schema != "", f.via == "request" && f.class == Registration:
			case (f.via == "proposal" || f.via == "job") && f.schema != "" && f.class != PreviewFile:
			case f.via == "task" && name == "workspace/tasks/"+f.id+"/task.json":
			default:
				return nil
			}
		}
		b, e := storage.Read(root, p)
		if e != nil {
			return e
		}
		s := classify(name, b)
		if s.via != "skip" {
			c.files[name] = s
		}
		return nil
	})
}

// lines keeps the lines of this study. shared names the first line that also
// belongs to another one. Such lines are left out of the result, but a share has to
// know their words.
func (c *catalog) lines(p string, f source) (out []byte, idx EventIndex, shared, err error) {
	idx = EventIndex{}
	n := 0
	for line := range bytes.SplitAfterSeq(f.data, []byte("\n")) {
		if len(line) > 0 {
			n++
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var ev jobs.Event
		if f.class == Event {
			json.Unmarshal(line, &ev)
			if ev.Type == "draft_saved" || ev.Type == "handed_back" {
				// These hold the researcher's own words. Their files are listed
				// as withheld, so the log must not carry the text instead.
				if c.owner(node{refs: []ref{{"task", ev.TaskID}}}) != foreign {
					c.unsaid = append(c.unsaid, line...)
				}
				continue
			}
		}
		said, ok := c.references(f.class, line)
		if !ok {
			return nil, nil, nil, atLine(Unclassified, p, n)
		}
		switch f.class {
		case Event:
			if ev.Type == "log_repaired" && len(said.refs) == 0 {
				continue
			}
		case Receipt:
			if len(said.refs) == 1 && c.undeclared[said.refs[0].id] {
				continue
			}
		}
		switch o := c.owner(said); o {
		case foreign:
			continue
		case local:
		case local | foreign:
			if shared == nil {
				shared = atLine(Shared, p, n)
			}
			c.unsaid = append(c.unsaid, line...)
			continue
		default:
			return nil, nil, nil, atLine(Unclassified, p, n)
		}
		if f.class == Event {
			idx = append(idx, ev.Seq)
		}
		out = append(out, line...)
	}
	return out, idx, shared, nil
}

func scan(runs, work string, s Study, eventsOnly bool) (*catalog, error) {
	if !storage.ID(s.ID) {
		return nil, fail(Invalid, "study")
	}
	d, e := branch.Open(runs, work)
	if e != nil {
		return nil, fail(Invalid, "roots")
	}
	defer d.Close()
	c := newCatalog(s)
	if r, e := os.OpenRoot(work); e == nil {
		c.imported = errors.Is(jobs.Received(r), jobs.ErrReceived)
		r.Close()
	}
	if c.imported {
		m, _, _, e := received(work, s)
		if e != nil {
			return nil, e
		}
		c.omitted, c.told = map[string]Item{}, m.Mainline
		for _, it := range m.Items {
			if it.Decision == Withhold && it.Reason == ExcludedRaw {
				c.omitted[it.Path] = it
			}
		}
		if e = c.raw.received(d, runs, m.Items); e != nil {
			return nil, e
		}
	}
	for _, x := range [][2]string{{"runs", runs}, {"workspace", work}} {
		root, e := os.OpenRoot(x[1])
		if e != nil {
			return nil, e
		}
		if x[0] == "runs" {
			e = c.identities(root, runs)
		}
		if e == nil {
			e = c.collect(root, x[0], eventsOnly)
		}
		root.Close()
		if e != nil {
			return nil, e
		}
	}
	if !c.found {
		return nil, fail(Empty, "study")
	}
	if c.imported {
		// Both were made for the handoff. A new one gets its own.
		delete(c.files, journalIndex)
		delete(c.files, "workspace/relocation.json")
	}
	for p := range c.files {
		delete(c.omitted, p)
	}
	if e := c.link(); e != nil {
		return nil, e
	}
	return c, nil
}

// returned reports a task input with the words of a handback, which is itself
// withheld.
func returned(data []byte) bool {
	var x struct {
		Takeover string `json:"takeover_id"`
	}
	return json.Unmarshal(data, &x) == nil && x.Takeover != ""
}

func (c *catalog) filter(q Request) (map[string]Reason, error) {
	withheld := map[string]Reason{}
	var unresolved, shared []string
	if _, ok := c.files[journal]; !ok {
		c.files[journal] = classify(journal, []byte{})
	}
	owners := map[string]owner{}
	told := map[string]bool{} // tasks whose model was given the words of a handback
	for p, f := range c.files {
		if f.class == Task && returned(f.data) {
			told[f.id] = true
		}
		owners[p] = c.resolve(p, f)
		if f.via == "busy" || (f.via == "pending" || f.via == "saving") && owners[p] != foreign {
			c.busy = append(c.busy, p)
		}
	}
	if len(c.busy) > 0 {
		slices.Sort(c.busy)
		return nil, fail(Unfinished, c.busy...)
	}
	if e := c.history(); e != nil {
		return nil, e
	}
	if e := c.replaced(owners, q); e != nil {
		return nil, e
	}
	var sharedLine, unknownLine error
	for _, p := range slices.Sorted(maps.Keys(owners)) {
		f, o := c.files[p], owners[p]
		if o == foreign {
			if f.class == Note {
				c.aside[p] = f
			}
			delete(c.files, p)
			continue
		}
		switch {
		case f.class == Control && f.via == "job" && o == unknown:
			unresolved = append(unresolved, p)
		case f.via == "private" || f.class == Policy || f.class == Control || f.class == Trial:
			withheld[p] = NotTransferable
		case f.via == "run" && c.undeclared[f.id]:
			withheld[p] = Undeclared
		case f.class == Unknown || o&unknown != 0:
			withheld[p] = Unclassified
			// A record that is partly ours must not disappear without a word.
			if o&local != 0 || f.via == "job" || f.via == "task" || f.class == Job || f.class == Task || f.class == Pending || f.class == Registration || f.class == Authorization || f.class == Event || f.class == Session || f.class == Note {
				unresolved = append(unresolved, p)
			}
		case o == local|foreign:
			shared = append(shared, p)
			withheld[p] = Shared
		case f.class == Task && (returned(f.data) || told[f.id] && strings.HasPrefix(p, "workspace/tasks/"+f.id+"/turns/")):
			// A reply may repeat what its model was told.
			withheld[p] = Unclassified
		}
		if q.Profile == Share && (withheld[p] == Shared || withheld[p] == Unclassified || withheld[p] == Undeclared) {
			f.class = Unknown
		}
		if f.via == "lines" {
			b, idx, mixed, e := c.lines(p, f)
			if e != nil && unknownLine == nil {
				unknownLine = e
			}
			if mixed != nil && sharedLine == nil {
				sharedLine = mixed
			}
			f.data = b
			if f.class == Event {
				c.files[journalIndex] = source{rule: rule{class: Event, via: "generated"}, data: storage.JSON(idx)}
			}
		}
		hash := estmodel.SHA(f.data)
		if withheld[p] == Undeclared {
		} else if c.raw.inputs[hash] || c.raw.placed(p) {
			f.class = Raw
			if !q.Settings.IncludeRaw {
				withheld[p] = ExcludedRaw
			}
		} else if withheld[p] == "" && !q.Settings.IncludeRaw && c.raw.repeats(f) {
			withheld[p] = ExcludedRaw // its class still tells who wrote the rest of it
		} else if f.class == Archive && c.scripts[hash] {
			f.class = Script
		}
		c.files[p] = f
	}
	if len(unresolved) > 0 {
		return nil, fail(Unclassified, unresolved...)
	}
	if unknownLine != nil {
		return nil, unknownLine
	}
	if !q.Settings.ExcludeShared {
		if len(shared) > 0 {
			return nil, fail(Shared, shared...)
		}
		if sharedLine != nil {
			return nil, sharedLine
		}
	}
	return withheld, nil
}
