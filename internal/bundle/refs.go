package bundle

import (
	"bytes"
	"encoding/json"
	"io"
	"path"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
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
	"job_id": "job", "parent": "job", "origin_step": "job", "task_id": "task",
	"target_decision": "decision",
}

// kinds are the values of a {kind, id} reference.
var kinds = map[string]string{
	"run": "run", "selection": "selection", "judgment": "judgment", "proposal": "proposal", "preview": "proposal",
	"sweep": "sweep", "adoption": "adoption", "authorization": "auth", "job": "job", "task": "task", "decision": "decision",
	"comparison": "table", "sequence": "table", "audit": "table",
}

// decides are the fields of a decision that hold references of any kind.
var decides = map[string]bool{"inputs": true, "evidence": true, "outputs": true, "target": true, "from_point": true}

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

// references reads all JSON values in data. ok is false for text that does not
// parse, whose references are therefore not all known.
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
	var walk func(v any, decided bool)
	walk = func(v any, decided bool) {
		switch x := v.(type) {
		case string:
			if decided && x != "" {
				n.refs = append(n.refs, ref{"", x})
			}
		case []any:
			for _, item := range x {
				walk(item, decided)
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
			if kind := text(x["kind"]); id != "" && kind != "" {
				if to, known := kinds[kind]; known {
					add(to, id)
				} else if decided {
					add(kind, id)
				}
			}
			for k, item := range x {
				if kind := edges[k]; kind != "" {
					if _, path := item.(string); !path || k != "runs" {
						add(kind, item)
					}
				}
				_, plain := item.(string)
				walk(item, class == DecisionFile && (decides[k] || decided && !plain))
			}
		}
	}
	d := json.NewDecoder(bytes.NewReader(data))
	for {
		var v any
		if e := d.Decode(&v); e == io.EOF {
			return n, true
		} else if e != nil {
			return n, false
		}
		walk(v, false)
	}
}

// own returns what one file says by itself. Archives are described by their
// declaration. Copied sources and outputs hold other people's field names.
func (c *catalog) own(p string, f source) node {
	switch {
	case f.class == Archive || f.class == Control || f.class == Unknown || f.via == "private" || f.via == "lines":
		return node{}
	case (f.class == Proposal || f.class == PreviewFile) && f.schema == "":
		return node{}
	}
	ext := path.Ext(p)
	if ext != ".json" && ext != ".jsonl" {
		return node{}
	}
	n, ok := c.references(f.class, f.data)
	if !ok && ext == ".json" {
		n.owner |= unknown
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
	case "run", "selection", "judgment", "proposal", "auth", "request", "sweep", "adoption", "job", "task", "table", "decision":
		return ref{f.via, f.id}, true
	}
	return ref{}, false
}

// node is record without the second result, for files that belong to none.
func (f source) node() ref {
	r, _ := f.record()
	return r
}

// depends returns the records that lead to one run: what it was derived from,
// who allowed it and the job that produced it.
func (c *catalog) depends(id string, r baseline.Record) map[ref]bool {
	out := map[ref]bool{{"run", id}: true}
	d := r.Derivation
	if d == nil {
		return out
	}
	out[ref{"run", d.BaseRun}] = true
	out[ref{"proposal", d.Proposal}] = true
	out[ref{"auth", d.Authorization}] = true
	out[ref{"request", d.RequestID}] = true
	out[ref{"job", jobs.ID(d.RequestID)}] = true
	for p, f := range c.files {
		switch {
		case p == "workspace/proposals/"+d.Proposal+"/proposal.json":
			var x branch.Proposal
			if json.Unmarshal(f.data, &x) == nil && x.Selection != nil {
				out[ref{"selection", x.Selection.ID}] = true
			}
		case p == "workspace/jobs/"+jobs.ID(d.RequestID)+"/job.json":
			if j, e := job(f); e == nil && j.TaskID != "" {
				out[ref{"task", j.TaskID}] = true
			}
		}
	}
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

// find resolves a bare identifier in a decision to every record with that name.
func (c *catalog) find(r ref) []ref {
	if r.kind != "" {
		return []ref{r}
	}
	var out []ref
	for _, kind := range []string{"run", "selection", "judgment", "proposal", "sweep", "adoption", "auth", "job", "task", "table", "decision"} {
		if c.nodes[ref{kind, r.id}] != nil {
			out = append(out, ref{kind, r.id})
		}
	}
	if out == nil {
		return []ref{r}
	}
	return out
}

// owner combines the studies of everything that n reaches. A record that is
// missing, or that names neither a study nor another record, stays unknown.
func (c *catalog) owner(n node) owner {
	o := n.owner
	seen := map[ref]bool{}
	for todo := n.refs; len(todo) > 0; todo = todo[1:] {
		for _, r := range c.find(todo[0]) {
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
	}
	if o == 0 {
		return unknown
	}
	return o
}

// key resolves a directory named after a study. Runs give its exact meaning.
// Without one, the prefix that Key writes is enough.
func (c *catalog) key(name string) owner {
	if o := c.keys[name]; o != 0 {
		return o
	}
	if id, ok := strings.CutPrefix(name, "synthetic-"); ok {
		return c.of(Study{id, true})
	}
	if id, ok := strings.CutPrefix(name, "real-"); ok {
		return c.of(Study{id, false})
	}
	return unknown
}

func (c *catalog) resolve(p string, f source) owner {
	n := c.own(p, f)
	switch f.via {
	case "private", "busy", "lines":
		return local
	case "":
		return unknown
	case "pending", "key":
		if f.class == Unknown {
			return unknown
		}
		n.owner |= c.key(f.id)
	default:
		if r, ok := f.record(); ok {
			n.refs = append(n.refs, r)
		}
	}
	return c.owner(n)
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
	for p, f := range c.files {
		if f.via == "job" && f.schema != "" {
			if j, e := job(f); e == nil && !j.Terminal() && c.resolve(p, f)&local != 0 {
				c.busy = append(c.busy, p)
			}
		}
	}
	return nil
}
