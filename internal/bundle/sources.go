package bundle

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

// Mask values are relative to the requested study. Combining references
// preserves both cross-study and unresolved dependencies.
type owner uint8

const (
	local   owner = 1
	foreign owner = 2
	unknown owner = 4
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
	at(`workspace/jobs/\.(dirty|registering)`, Job, "busy"),
	at(`workspace/active/([^/]+)`, Control, "job"),
	at(`workspace/selections/([^/]+)/selection\.json`, Selection, "selection", "selection"),
	at(`workspace/judgments/([^/]+)/v[0-9]+\.json`, Judgment, "judgment", "judgment"),
	at(`workspace/proposals/([^/]+)/proposal\.json`, Proposal, "proposal", "proposal"),
	at(`workspace/proposals/([^/]+)/source/.+`, Proposal, "proposal"),
	at(`workspace/proposals/([^/]+)/previews/[0-9]+/preview\.json`, PreviewFile, "proposal", "preview"),
	at(`workspace/proposals/([^/]+)/(previews|http-previews)/.+`, PreviewFile, "proposal"),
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
	at(`workspace/decisions/[^/]+\.json`, DecisionFile, "study", "decision"),
	at(`workspace/decisions/intents/[^/]+\.json`, DecisionFile, "study"),
	at(`workspace/sessions/([^/]+)/pending\.json`, Session, "pending"),
	at(`workspace/sessions/([^/]+)/session\.lock`, Control, "key"),
	at(`workspace/sessions/([^/]+)/(activity\.jsonl|breakpoints/[^/]+/(v[0-9]+|conflicts/[0-9]+)\.json)`, Session, "key"),
	at(`workspace/notes/([^/]+)/[^/]+/[^/]+/(v[0-9]+|conflicts/[^/]+)\.json`, Note, "key"),
	at(`workspace/mainline/([^/]+)/v[0-9]+\.json`, Mainline, "key"),
	at(`workspace/discussion-releases/.+`, Discussion, "study"),
	at(`workspace/comparisons/[^/]+\.lock`, Control, "skip"),
	at(`workspace/comparisons/([^/]+)\.saving\.json`, Comparison, "saving"),
	at(`workspace/comparisons/([^/]+)\.saved\.json`, Comparison, "saved", "comparison-save"),
	at(`workspace/comparisons/([^/]+)\.json`, Comparison, "table"),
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
	study           Study
	files           map[string]source
	owners          map[string]owner
	runs            map[string]baseline.Record
	decl            map[string]*lineage.Declaration
	inputs, scripts map[string]bool
	busy            []string
}

func (c *catalog) put(kind, id string, o owner) {
	if id != "" {
		c.owners[kind+"/"+id] |= o
	}
}

func (c *catalog) get(kind, id string) owner {
	if v := c.owners[kind+"/"+id]; v != 0 {
		return v
	}
	return unknown
}

func (c *catalog) of(s Study) owner {
	if s.ID == "" {
		return unknown
	}
	if s == c.study {
		return local
	}
	return foreign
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
			return nil
		}
		if !d.Type().IsRegular() {
			return fail(Invalid, "entry")
		}
		name := prefix + "/" + p
		if eventsOnly {
			f := classify(name, nil)
			switch f.via {
			case "run":
				if name != "runs/"+f.id+"/run.json" {
					return nil
				}
			case "selection", "proposal", "job":
				if f.schema == "" {
					return nil
				}
			case "request":
				if f.class != Registration {
					return nil
				}
			case "lines":
				if f.class != Event {
					return nil
				}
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

func declaration(v *baseline.VerifiedRun) (*lineage.Declaration, error) {
	var result *lineage.Declaration
	for _, f := range v.Manifest.Files {
		if f.Role != "support" || !strings.HasSuffix(f.Path, ".lineage.json") {
			continue
		}
		b, e := v.Evidence("evidence/files/" + f.Path)
		var d lineage.Declaration
		if result != nil || e != nil || json.Unmarshal(b, &d) != nil || d.Schema != "ariadne.lineage/v1" || d.Synthetic != v.Manifest.Synthetic || !storage.ID(d.Study.ID) {
			return nil, fail(Unclassified, "lineage")
		}
		result = &d
	}
	if result == nil {
		return nil, fail(Unclassified, "lineage")
	}
	return result, nil
}

func RunStudy(runs, id string) (Study, error) {
	v, e := estmodel.Archive(runs, id)
	if e != nil {
		return Study{}, fail(Invalid, "run")
	}
	defer v.Close()
	d, e := declaration(v)
	if e != nil {
		return Study{}, e
	}
	return Study{d.Study.ID, d.Synthetic}, nil
}

func (c *catalog) run(runs, id string) error {
	v, e := estmodel.Archive(runs, id)
	if e != nil {
		return fail(Invalid, "runs/"+id)
	}
	defer v.Close()
	d, e := declaration(v)
	if e != nil {
		return e
	}
	s := Study{d.Study.ID, d.Synthetic}
	o := c.of(s)
	c.put("run", id, o)
	c.put("key", s.Key(), o)
	c.put("key", s.ID, o)
	if o == local {
		c.runs[id] = v.Record
		c.decl[id] = d
		for _, f := range v.Manifest.Files {
			switch f.Role {
			case "input":
				c.inputs[f.SHA256] = true
			case "script":
				c.scripts[f.SHA256] = true
			}
		}
	}
	return nil
}

type binding struct {
	ID, Proposal, Sweep, Selection, Run string
	BaseRun                             string `json:"base_run"`
	Base                                branch.Base
	Context                             struct{ Run string }
	Items                               []branch.Item
}

func (c *catalog) bind(x binding) owner {
	var o owner
	for _, id := range []string{x.BaseRun, x.Run, x.Base.Run, x.Context.Run} {
		if id != "" {
			o |= c.get("run", id)
		}
	}
	if x.Proposal != "" {
		o |= c.get("proposal", x.Proposal)
	}
	if x.Sweep != "" {
		o |= c.get("sweep", x.Sweep)
	}
	if x.Selection != "" {
		o |= c.get("selection", x.Selection)
	}
	return o
}

type tableMeta struct {
	Schema         string
	Study          Study
	Run            string
	Evidence, Rows []struct{ Run string }
}

func (c *catalog) table(data []byte) owner {
	var v tableMeta
	if json.Unmarshal(data, &v) != nil {
		return unknown
	}
	var o owner
	switch v.Schema {
	case specdiff.SequenceSchema, specdiff.ListsSchema, specdiff.InferenceSchema, specdiff.EnginesSchema:
		o = c.of(v.Study)
	case "ariadne.audit-result/v1":
		o = c.get("run", v.Run)
	case "ariadne.contrast/v1":
	default:
		return unknown
	}
	for _, x := range append(v.Evidence, v.Rows...) {
		o |= c.get("run", x.Run)
	}
	return o
}

func (c *catalog) index() error {
	// Resolve roots before dependent objects. Task.study is display-only.
	for _, via := range []string{"selection", "proposal", "sweep", "judgment", "adoption", "auth", "request", "table", "job"} {
		for p, f := range c.files {
			if f.via != via || f.class == Unknown {
				continue
			}
			var x binding
			var o owner
			switch via {
			case "job":
				if f.schema == "" {
					continue
				}
				var j jobs.Job
				if json.Unmarshal(f.data, &j) != nil || j.ID != f.id || jobs.ID(j.RequestID) != j.ID {
					return fail(Unclassified, p)
				}
				o = c.get("request", j.RequestID)
				if j.Proposal != "" {
					o = c.get("proposal", j.Proposal)
					if req := c.owners["request/"+j.RequestID]; req != 0 {
						o |= req
					}
				}
				c.put("task", j.TaskID, o)
				if !j.Terminal() && o&local != 0 {
					c.busy = append(c.busy, p)
				}
			case "proposal":
				if f.schema == "" {
					continue
				}
				var prop branch.Proposal
				if json.Unmarshal(f.data, &prop) != nil || prop.ID != f.id {
					continue
				}
				o = c.get("run", prop.Base.Run)
				if prop.Selection != nil {
					o |= c.get("selection", prop.Selection.ID)
				}
			case "table":
				o = c.table(f.data)
			default:
				if f.schema == "" && f.class != Registration {
					continue
				}
				if json.Unmarshal(f.data, &x) != nil {
					continue
				}
				if via == "auth" {
					for _, it := range x.Items {
						o |= c.bind(binding{Proposal: it.Proposal, Sweep: it.Sweep})
					}
				} else {
					o = c.bind(x)
				}
			}
			c.put(via, f.id, o)
		}
	}
	return nil
}

func (c *catalog) resolve(f source) owner {
	switch f.via {
	case "private", "busy", "lines":
		return local
	case "study":
		var x struct{ Study Study }
		if json.Unmarshal(f.data, &x) == nil {
			return c.of(x.Study)
		}
	case "saved", "saving":
		return c.get("table", f.id)
	case "pending", "key":
		var x struct{ Study Study }
		if json.Unmarshal(f.data, &x) == nil && x.Study.ID != "" {
			return c.of(x.Study)
		}
		return c.get("key", f.id)
	case "http", "binding":
		var x binding
		if json.Unmarshal(f.data, &x) != nil {
			return unknown
		}
		if f.via == "binding" {
			return c.bind(x)
		}
		via := f.id
		if via == "preview" {
			via = "proposal"
		} else if via == "authorization" {
			via = "auth"
		}
		return c.get(via, x.ID)
	default:
		return c.get(f.via, f.id)
	}
	return unknown
}

func (c *catalog) lines(f source) ([]byte, EventIndex, error) {
	var out []byte
	idx := EventIndex{}
	var last int64
	for line := range bytes.SplitAfterSeq(f.data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var o owner
		var ev jobs.Event
		switch f.class {
		case Receipt:
			var x struct {
				Run string `json:"run_id"`
			}
			if json.Unmarshal(line, &x) == nil {
				o = c.get("run", x.Run)
			}
		case Refusal:
			var x branch.Refusal
			if json.Unmarshal(line, &x) == nil {
				o = c.get("proposal", x.Proposal)
			}
		case Event:
			if json.Unmarshal(line, &ev) != nil || ev.Seq <= last || line[len(line)-1] != '\n' {
				return nil, nil, fail(Invalid, "events.jsonl")
			}
			last = ev.Seq
			if ev.TaskID != "" {
				o = c.get("task", ev.TaskID)
			}
			if ev.JobID != "" {
				o |= c.get("job", ev.JobID)
			}
			if ev.Type == "log_repaired" && o == 0 {
				continue
			}
		}
		if o == foreign {
			continue
		}
		if o != local {
			return nil, nil, fail(Unclassified, string(f.class))
		}
		if f.class == Event {
			idx = append(idx, ev.Seq)
		}
		out = append(out, line...)
	}
	return out, idx, nil
}

func scan(runs, work string, s Study, eventsOnly bool) (*catalog, error) {
	if !storage.ID(s.ID) {
		return nil, fail(Invalid, "study")
	}
	d, e := branch.Open(runs, work)
	if e != nil {
		return nil, fail(Invalid, "roots")
	}
	d.Close()
	c := &catalog{s, map[string]source{}, map[string]owner{}, map[string]baseline.Record{}, map[string]*lineage.Declaration{}, map[string]bool{}, map[string]bool{}, nil}
	for prefix, dir := range map[string]string{"runs": runs, "workspace": work} {
		root, e := os.OpenRoot(dir)
		if e != nil {
			return nil, e
		}
		e = c.collect(root, prefix, eventsOnly)
		root.Close()
		if e != nil {
			return nil, e
		}
	}
	for p, f := range c.files {
		if f.class == Archive && path.Base(p) == "run.json" && p == "runs/"+f.id+"/run.json" {
			if e := c.run(runs, f.id); e != nil {
				return nil, e
			}
		}
	}
	if len(c.runs) == 0 {
		return nil, fail(Empty, "study")
	}
	if e := c.index(); e != nil {
		return nil, e
	}
	return c, nil
}

func (c *catalog) filter(q Request) (map[string]Reason, error) {
	withheld := map[string]Reason{}
	var unresolved, shared []string
	if _, ok := c.files["workspace/events.jsonl"]; !ok {
		c.files["workspace/events.jsonl"] = classify("workspace/events.jsonl", []byte{})
	}
	for p, f := range c.files {
		if f.via == "generated" {
			continue
		}
		o := c.resolve(f)
		if o == foreign {
			delete(c.files, p)
			continue
		}
		switch {
		case f.via == "busy" || f.via == "pending" || f.via == "saving":
			c.busy = append(c.busy, p)
		case f.class == Control && f.via == "job" && o == unknown:
			unresolved = append(unresolved, p)
		case f.via == "private" || f.class == Control || f.class == Trial:
			withheld[p] = NotTransferable
		case f.class == Unknown || o&unknown != 0 || o == 0:
			withheld[p] = Unclassified
			if f.via == "job" || f.via == "task" || f.class == Job || f.class == Task || f.class == Pending || f.class == Registration || f.class == Authorization || f.class == Event || f.class == Session {
				unresolved = append(unresolved, p)
			}
		case o == local|foreign:
			shared = append(shared, p)
			withheld[p] = Shared
		}
		if q.Profile == Share && (withheld[p] == Shared || withheld[p] == Unclassified) {
			f.class = Unknown
		}
		if f.via == "lines" {
			b, idx, e := c.lines(f)
			if e != nil {
				return nil, e
			}
			f.data = b
			if f.class == Event {
				c.files["workspace/events-index.json"] = source{rule: rule{class: Event, via: "generated"}, data: storage.JSON(idx)}
			}
		}
		hash := estmodel.SHA(f.data)
		if c.inputs[hash] {
			f.class = Raw
			if !q.Settings.IncludeRaw {
				withheld[p] = ExcludedRaw
			}
		} else if f.class == Archive && c.scripts[hash] {
			f.class = Script
		}
		c.files[p] = f
	}
	for _, v := range []struct {
		code  Reason
		paths []string
	}{{Unfinished, c.busy}, {Unclassified, unresolved}, {Shared, shared}} {
		if len(v.paths) > 0 && (v.code != Shared || !q.Settings.ExcludeShared) {
			slices.Sort(v.paths)
			return nil, fail(v.code, v.paths...)
		}
	}
	return withheld, nil
}
