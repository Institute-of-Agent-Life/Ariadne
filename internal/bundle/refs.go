package bundle

import (
	"bytes"
	"cmp"
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Mask values are relative to the requested study. Combining references
// preserves both cross-study and unresolved dependencies.
type owner uint8

const (
	local   owner = 1
	foreign owner = 2
	unknown owner = 4
)

// ref names one record, or one run, that another record depends on.
type ref struct{ kind, id string }

// node collects what all files of one record say about its study. Runs state
// their study in the sealed declaration. Everything else follows references.
type node struct {
	owner owner
	refs  []ref
}

// edges lists every field that carries ownership, at any depth of any record.
// An authorization is a permission, not content, so it is not followed. The
// study named in a task is display text.
var edges = map[string]string{
	"run": "run", "run_id": "run", "base_run": "run", "runs": "run",
	"selection": "selection", "proposal": "proposal", "sweep": "sweep",
	"job_id": "job", "parent": "job", "continues": "job", "reuse_from": "job", "origin_step": "step",
	"task_id": "task", "continues_from": "task", "target_decision": "decision",
}

// special lists fields that are references in one class of record. Elsewhere the
// same names hold other values.
var special = map[Class]map[string]string{
	Proposal: {"parents": "proposal", "judgment": "judgment"},
}

// requested are the fields of a comparison request.
var requested = map[string]string{
	"original_old": "run", "common_old": "run", "common_new": "run", "original_new": "run", "joint_sample": "run", "joint_spec": "run",
	"a": "run", "b": "run", "base": "run", "against": "run", "ref": "run", "grid": "run",
}

// kinds are the values of a {kind, id} reference.
var kinds = map[string]string{
	"run": "run", "selection": "selection", "judgment": "judgment", "proposal": "proposal", "preview": "proposal",
	"sweep": "sweep", "adoption": "adoption", "authorization": "auth", "job": "job", "task": "task", "decision": "decision",
	"comparison": "table", "sequence": "table", "audit": "table",
}

// placed are the kinds of a reference that names a file, which tells its study.
var placed = map[string]bool{"note": true, "mainline": true, "hypothesis": true, "explanation": true, "finding": true}

// uncited are the fields in which a decision and its intent hold kinds of other
// things: the parts of runs that the researcher had opened, which belong to the
// run beside them, and copies of the records that were written.
var uncited = map[string]bool{"seen": true, "files": true, "index": true}

func (c *catalog) of(s Study) owner {
	if s.ID == "" {
		return unknown
	}
	if s == c.study {
		return local
	}
	return foreign
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

// references reads the one JSON value in data. ok is false for text that does
// not parse as such, whose references are therefore not all known.
func (c *catalog) references(class Class, data []byte) (n node, ok bool) {
	add := func(kind string, v any) {
		switch x := v.(type) {
		case string:
			if x != "" {
				n.refs = append(n.refs, ref{kind, x})
			}
		case []any:
			for _, item := range x {
				if s := text(item); s != "" {
					n.refs = append(n.refs, ref{kind, s})
				}
			}
		case object:
			if id := text(x["id"]); id != "" {
				n.refs = append(n.refs, ref{kind, id})
			}
		}
	}
	// cited is set where every kind is that of a reference.
	var walk func(v any, request, cited bool)
	walk = func(v any, request, cited bool) {
		switch x := v.(type) {
		case []any:
			for _, item := range x {
				walk(item, request, cited)
			}
		case object:
			id := text(x["id"])
			if synthetic, is := x["synthetic"].(bool); is {
				if id != "" && len(x) == 2 {
					n.owner |= c.of(Study{id, synthetic})
				}
				study := text(x["study"])
				if ctx, is := x["context"].(object); is && study == "" {
					study = text(ctx["study"])
				}
				if study != "" {
					n.owner |= c.of(Study{study, synthetic})
				}
			}
			kind := text(x["kind"])
			if to := kinds[kind]; to != "" {
				add(to, id)
			} else if cited && kind != "" && x["schema"] == nil && !placed[kind] {
				// The study of a record that nothing here can follow is not known.
				n.owner |= unknown
			}
			if file := text(x["file"]); file != "" {
				// Notes and mainlines have no identifier. Their file names them.
				from := classify("workspace/"+file, nil)
				if rest, is := strings.CutPrefix(file, "reasoning/"); is {
					dir, _, _ := strings.Cut(rest, "/")
					from = source{rule: rule{via: "folder"}, id: dir}
				}
				n.owner |= c.place(from)
			}
			for k, item := range x {
				if class == Task && k == "response" {
					continue // what a model said; the jobs it led to say what is real
				}
				if class == Discussion && k == "task_id" {
					continue // an unsent message has no task yet, and says its study itself
				}
				kind := cmp.Or(edges[k], special[class][k])
				if request {
					kind = cmp.Or(kind, requested[k])
					if pin, is := item.(string); is && k == "sweep" {
						id, _, _ := strings.Cut(pin, ":") // the rest is a version
						item = id
					}
				}
				if kind != "" {
					if _, path := item.(string); !path || k != "runs" {
						add(kind, item)
					}
				}
				walk(item, class == Comparison && k == "request", cited && !uncited[k])
			}
		}
	}
	var v any
	if json.Unmarshal(data, &v) != nil {
		return n, false
	}
	walk(v, false, class == DecisionFile)
	return n, true
}

// own returns what one file says by itself. Archives are described by their
// declaration. Copied sources and outputs hold other people's field names.
func (c *catalog) own(p string, f source) node {
	switch {
	case f.class == Archive || f.class == Control || f.class == Unknown || f.class == Policy || f.via == "private" || f.via == "lines":
		return node{}
	case (f.class == Proposal || f.class == PreviewFile) && f.schema == "":
		return node{}
	}
	ext := path.Ext(p)
	if ext != ".json" && ext != ".jsonl" {
		return node{}
	}
	values := [][]byte{f.data}
	if ext == ".jsonl" {
		values = bytes.Split(f.data, []byte("\n"))
	}
	var n node
	for _, b := range values {
		if ext == ".jsonl" && len(bytes.TrimSpace(b)) == 0 {
			continue
		}
		x, ok := c.references(f.class, b)
		if !ok {
			x.owner |= unknown
		}
		n.owner |= x.owner
		n.refs = append(n.refs, x.refs...)
	}
	if f.via == "http" {
		var x struct{ ID string }
		json.Unmarshal(f.data, &x)
		if kind := kinds[f.id]; kind != "" && x.ID != "" {
			n.refs = append(n.refs, ref{kind, x.ID})
		} else {
			n.owner |= unknown
		}
	}
	return n
}

// record returns the node that a file belongs to.
func (f source) record() (ref, bool) {
	switch f.via {
	case "saved", "saving":
		return ref{"table", f.id}, true
	case "intent":
		// It holds all that the decision wrote, so neither goes without the other.
		return ref{"decision", decisions.ID(f.id)}, true
	case "run", "selection", "judgment", "proposal", "auth", "request", "sweep", "adoption", "job", "task", "table", "decision", "change":
		return ref{f.via, f.id}, true
	}
	return ref{}, false
}

// node is record without the second result, for files that belong to none.
func (f source) node() ref {
	r, _ := f.record()
	return r
}

// member names the part of a record that a file belongs to. The previews of a
// proposal, the steps of a task and the indexes of requests are separate,
// because a run rests on some of them only.
func (f source) member(p string) ref {
	r := f.node()
	if indexes.MatchString(p) {
		return ref{"index", p}
	}
	if m := previewed.FindStringSubmatch(p); r.kind == "proposal" && m != nil {
		return ref{"preview", r.id + "/" + m[1]}
	}
	// Lists that are written after the fact are not what a run came from.
	if r.kind == "proposal" && strings.HasSuffix(p, "/previews/index.json") || r.kind == "sweep" && strings.HasPrefix(path.Base(p), "summary-") {
		return ref{}
	}
	if m := claimed.FindStringSubmatch(p); m != nil {
		return ref{"request", m[1]}
	}
	return r
}

var (
	previewed = regexp.MustCompile("/(?:http-)?previews/([0-9]+)/")
	claimed   = regexp.MustCompile("^workspace/(?:preview-claims|void)/([^/]+)\\.json$")
	indexes   = regexp.MustCompile("^workspace/(?:tasks/[^/]+/steps/[^/]+|http-requests/(?:preview|sweep)/[^/]+\\.json)$")
)

// swept names the sweep that a job worked for, and the request that began it.
func swept(j jobs.Job) (sweep, request string) {
	var args struct {
		Sweep   string
		Request string `json:"request_id"`
	}
	json.Unmarshal(j.Args, &args)
	return args.Sweep, args.Request
}

// step is where the store registers a job under its parent.
func step(j jobs.Job) string {
	key, _ := json.Marshal([]string{j.Parent, j.StepKey})
	return "workspace/tasks/" + j.TaskID + "/steps/" + estmodel.SHA(key)
}

// depends returns the records that lead to one run: what it was derived from,
// who allowed it, and the jobs that made the run and its preview. A record that
// is lost still counts, because the one that names it is read here.
func (c *catalog) depends(id string) map[ref]bool {
	out := map[ref]bool{}
	previews := map[string][]jobs.Job{}
	for p, f := range c.files {
		if f.via == "job" && f.schema != "" {
			if j, e := job(f); e == nil && j.Kind == "preview" {
				key := j.Proposal + "/" + strconv.Itoa(j.Version)
				previews[key] = append(previews[key], j)
			}
		} else if m := previewed.FindStringSubmatch(p); f.via == "proposal" && m != nil && path.Base(p) == "owner.json" {
			// The owner names the job also when job.json is lost. A sweep makes
			// many previews for one request, so its jobs are named by the owner.
			var x map[string]string
			if json.Unmarshal(f.data, &x) != nil || x["request_id"] == "" {
				continue
			}
			args, _ := json.Marshal(x)
			request, key := x["request_id"], f.id+"/"+m[1]
			if x["sweep"] != "" {
				request = "preview-" + estmodel.SHA(args)[:32]
			}
			previews[key] = append(previews[key], jobs.Job{ID: jobs.ID(request), Binding: jobs.Binding{RequestID: request, Args: args}})
		}
	}
	read := func(p string, v any) bool { return json.Unmarshal(c.files["workspace/"+p].data, v) == nil }
	var add func(kind, id string)
	add = func(kind, id string) {
		r := ref{kind, id}
		if id == "" || out[r] {
			return
		}
		out[r] = true
		switch kind {
		case "run":
			var x baseline.Record
			if json.Unmarshal(c.files["runs/"+id+"/run.json"].data, &x) != nil || x.Derivation == nil {
				return
			}
			d := x.Derivation
			add("run", d.BaseRun)
			add("proposal", d.Proposal)
			add("preview", d.Proposal+"/"+strconv.Itoa(d.Preview.Version))
			add("auth", d.Authorization)
			add("request", d.RequestID)
			add("job", jobs.ID(d.RequestID))
		case "proposal":
			var x branch.Proposal
			if !read("proposals/"+id+"/proposal.json", &x) {
				return
			}
			if x.Selection != nil {
				add("selection", x.Selection.ID)
			}
			if x.Judgment != nil {
				add("judgment", x.Judgment.ID)
			}
			for _, p := range x.Parents {
				add("proposal", p)
			}
		case "preview":
			for _, j := range previews[id] {
				add("job", j.ID)
				add("request", j.RequestID)
				if sweep, request := swept(j); sweep != "" {
					add("sweep", sweep)
					add("index", "workspace/http-requests/sweep/"+request+".json")
				} else {
					add("index", "workspace/http-requests/preview/"+j.RequestID+".json")
				}
			}
		case "job":
			var j jobs.Job
			if !read("jobs/"+id+"/job.json", &j) {
				return
			}
			sweep, _ := swept(j)
			add("sweep", sweep)
			add("request", j.RequestID)
			add("task", j.TaskID)
			add("index", step(j))
			for _, next := range []string{j.Parent, j.Continues, j.ReuseFrom} {
				add("job", next)
			}
		}
	}
	add("run", id)
	return out
}

func (c *catalog) node(r ref) *node {
	n := c.nodes[r]
	if n == nil {
		n = &node{}
		c.nodes[r] = n
	}
	return n
}

// owner combines the studies of everything that n reaches. A record that is
// missing, or that names neither a study nor another record, stays unknown.
func (c *catalog) owner(n node) owner {
	o := n.owner
	seen := map[ref]bool{}
	for todo := n.refs; len(todo) > 0; todo = todo[1:] {
		r := todo[0]
		if r.kind == "step" {
			// It may bear any name, and leads further only when it names a job.
			if r.kind = "job"; c.nodes[r] == nil {
				continue
			}
		}
		if seen[r] {
			continue
		}
		seen[r] = true
		next := c.nodes[r]
		if next == nil || next.owner == 0 && len(next.refs) == 0 {
			o |= unknown
			continue
		}
		o |= next.owner
		todo = append(todo, next.refs...)
	}
	if o == 0 {
		return unknown
	}
	return o
}

// place resolves a file that lies in the directory of its study. The trials
// name theirs with Key.
func (c *catalog) place(f source) owner {
	switch f.via {
	case "key":
		if id, ok := strings.CutPrefix(f.id, "synthetic-"); ok {
			return c.of(Study{id, true})
		}
		if id, ok := strings.CutPrefix(f.id, "real-"); ok {
			return c.of(Study{id, false})
		}
		return unknown
	case "pending", "folder":
		if s, ok := decisions.StudyOf(f.id); ok {
			return c.of(Study(s))
		}
		if f.class == Policy && f.id != c.study.ID {
			return foreign // from before the name of the directory said the kind
		}
		return unknown
	}
	return 0
}

func (c *catalog) resolve(p string, f source) owner {
	n := c.own(p, f)
	switch f.via {
	case "private", "busy", "lines":
		return local
	case "":
		return unknown
	case "pending", "key", "folder":
		if f.class == Unknown {
			return unknown
		}
		n.owner |= c.place(f)
	default:
		if r, ok := f.record(); ok {
			n.refs = append(n.refs, r)
		}
	}
	o := c.owner(n)
	if f.via == "change" && o&local != 0 {
		// Two studies can replace the same script by the same one. The record of
		// that names neither, and what it holds is in both.
		return local
	}
	return o
}

// orphan reads the index of a request for a decision. If the decision itself is
// lost, the versions of the mainline that it wrote still say whose it was and what
// it rested on, provided that they are all there and name the request. Nothing else
// that it can have written does, and then it stays unresolved.
func (c *catalog) orphan(f source) {
	var x struct {
		Request  string `json:"request_id"`
		ID       string
		Complete bool
		Planned  []string
	}
	if json.Unmarshal(f.data, &x) != nil || !x.Complete || x.ID != decisions.ID(x.Request) {
		return
	}
	var told node
	for _, name := range x.Planned {
		v := c.files["workspace/"+name]
		var m decision.Mainline
		if json.Unmarshal(v.data, &m); v.class != Mainline || m.DecisionRequestID != x.Request {
			return
		}
		said := c.own(name, v)
		told.owner |= said.owner | c.place(v)
		told.refs = append(told.refs, said.refs...)
	}
	n := c.node(ref{"decision", x.ID})
	n.owner |= told.owner
	n.refs = append(n.refs, told.refs...)
}

// link reads every record once. Afterwards ownership only follows the graph.
func (c *catalog) link() error {
	for p, f := range c.files {
		r, ok := f.record()
		if !ok || f.class == Unknown || f.via == "run" && f.class == Archive {
			continue
		}
		if f.via == "table" || f.schema != "" {
			var x struct{ ID string }
			if json.Unmarshal(f.data, &x); f.via != "table" && f.via != "adoption" && x.ID != "" && x.ID != f.id {
				c.node(r).owner |= unknown
			}
		}
		if f.via == "proposal" && f.schema != "" || f.via == "job" && f.schema != "" {
			// A code change does not name its study. Whoever uses it does.
			var x struct {
				Code   struct{ ID string }
				Change string `json:"code_change"`
			}
			json.Unmarshal(f.data, &x)
			if id := cmp.Or(x.Code.ID, x.Change); id != "" {
				change := c.node(ref{"change", id})
				change.refs = append(change.refs, r)
			}
		}
		n, to := c.own(p, f), c.node(r)
		to.owner |= n.owner
		for _, x := range n.refs {
			if x != r {
				to.refs = append(to.refs, x)
			}
		}
		if f.via != "job" || f.schema == "" {
			continue
		}
		j, e := job(f)
		if e != nil {
			return fail(Unclassified, p)
		}
		if _, e := c.files["workspace/requests/"+j.RequestID+".json"]; e {
			to.refs = append(to.refs, ref{"request", j.RequestID})
		}
		if j.TaskID != "" {
			task := c.node(ref{"task", j.TaskID})
			task.refs = append(task.refs, r)
		}
	}
	for _, f := range c.files {
		if f.via == "http" && f.id == "decision" {
			c.orphan(f)
		}
	}
	for p, f := range c.files {
		if f.via == "job" && f.schema != "" {
			if j, e := job(f); e == nil && !j.Terminal() && c.resolve(p, f)&local != 0 {
				c.busy = append(c.busy, p)
			}
		}
	}
	return nil
}
