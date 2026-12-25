package egress

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func uniqueJSON(b []byte) bool { return jobs.UniqueJSON(b) }
func strict(b []byte, x any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if !uniqueJSON(b) || d.Decode(x) != nil {
		return ErrRestricted
	}
	return nil
}

func (r *Report) UnmarshalJSON(b []byte) error {
	type wire Report
	return strict(b, (*wire)(r))
}
func (r *Reference) UnmarshalJSON(b []byte) error {
	type wire Reference
	return strict(b, (*wire)(r))
}

type input struct {
	Schema string    `json:"schema"`
	TaskID string    `json:"task_id"`
	By     string    `json:"by"`
	Text   string    `json:"text"`
	At     time.Time `json:"at"`
	// Takeover names the handback whose words were copied into the text.
	Takeover string `json:"takeover_id,omitempty"`
}

// owned reads a task that a delivery refers to. It has to be of the same study.
func (c *Catalog) owned(s *jobs.Store, id string, a Access) error {
	t, e := taskFor(s, id)
	if e != nil {
		return e
	}
	return a.owns(lineage.Identify(s.Root, c.runs, t))
}
func taskFor(s *jobs.Store, id string) (jobs.Task, error) {
	var t jobs.Task
	if !identifier.MatchString(id) {
		return t, ErrRestricted
	}
	b, e := s.Root.ReadFile("tasks/" + id + "/task.json")
	if e != nil || strict(b, &t) != nil || t.ID != id || t.Study == "" {
		return t, ErrRestricted
	}
	return t, nil
}

// RecordInput is only for the researcher input handler. Stage never creates inputs.
func RecordInput(s *jobs.Store, task, by, text string) (string, error) {
	return RecordDecision(s, task, by, text, "")
}

// RecordDecision is RecordInput for the words of a handback. The copy keeps
// its origin, so that it can be held back wherever the handback itself is.
func RecordDecision(s *jobs.Store, task, by, text, takeover string) (string, error) {
	var id string
	e := s.Locked(func() error {
		if _, e := taskFor(s, task); e != nil || by == "" || text == "" || !utf8.ValidString(text) {
			return ErrRestricted
		}
		b, e := json.Marshal(input{"ariadne.task-input/v1", task, by, text, time.Now().UTC(), takeover})
		if e != nil {
			return e
		}
		id = "in-" + hash(b)[:32]
		dir := "tasks/" + task + "/inputs"
		if e = s.Root.MkdirAll(dir, 0700); e != nil {
			return e
		}
		return write(s.Root, dir+"/"+id+".json", os.O_EXCL, b, nil)
	})
	return id, e
}

// InputFile is where the words of the researcher to a task lie.
func InputFile(task, id string) string { return "tasks/" + task + "/inputs/" + id + ".json" }

// Words returns an input as it was recorded.
func Words(s *jobs.Store, task, id string) (string, error) {
	var x input
	b, e := s.Root.ReadFile(InputFile(task, id))
	if e != nil || id != "in-"+hash(b)[:32] || strict(b, &x) != nil || x.Schema != "ariadne.task-input/v1" || x.TaskID != task || x.By == "" || x.At.IsZero() {
		return "", ErrRestricted
	}
	return x.Text, nil
}

type response = jobs.Response

func inherits(old Record, a Access, sel selection, reply bool) error {
	if !old.Passed || old.Recipient != a.Recipient {
		return ErrRestricted
	}
	if same, e := old.same(a); e != nil || !same {
		return deny(e)
	}
	may := false
	switch old.Level {
	case "summary":
		may = reply || a.Level != "full"
	case "excerpt":
		may = a.Level == "excerpt" && old.Selection == a.Selection && old.SelectionSHA256 == sel.digest
	case "full":
		may = reply && a.Level == "full"
	}
	if !may {
		return ErrRestricted
	}
	return nil
}

// Inherits reports whether a reply to an earlier delivery may be sent on at the given
// access. Without the receipt of that very delivery, with its digest and its level,
// nobody knows, and the error names the receipt.
func (c *Catalog) Inherits(s *jobs.Store, id, sha, level string, a Access) (ok bool, e error) {
	e = s.Locked(func() error {
		st, e := c.audit(s.Root, a)
		if e != nil {
			return e
		}
		var sel selection
		if a.Level == "excerpt" {
			if sel, e = c.selection(s, a.Selection); e != nil {
				return e
			}
		}
		old := st.records[id]
		if !old.Passed || old.SHA256 != sha || old.Level != level {
			return invalid(receipt(id))
		}
		e = inherits(old, a, sel, true)
		if ok = e == nil; errors.Is(e, ErrRestricted) {
			return nil // which is the answer
		}
		return e
	})
	return ok, e
}

func replyBody(s *jobs.Store, j *jobs.Job, a Access, sel selection, st *state) (response, error) {

	bad := func() (response, error) { return response{}, ErrRestricted }
	ctx := st.records[j.ContextID]
	if j.Kind != "model_turn" || j.Executor != a.Recipient || j.Accepted == "" || j.Receipt == nil || j.Receipt.JobID != j.ID || j.ContextSHA256 != ctx.SHA256 {
		return bad()
	}
	if e := inherits(ctx, a, sel, true); e != nil {
		return response{}, e
	}
	if _, e := readContent(s.Root, ctx); e != nil {
		return bad()
	}
	_, t, e := s.Turn(j)
	if e != nil || t.Channel != ctx.Channel {
		return bad()
	}
	return t.Response, nil
}
func status(j *jobs.Job) (any, error) {
	if !slices.Contains([]string{"run", "preview", "model_turn", "tool_call", "assist", "yuki"}, j.Kind) ||
		!slices.Contains([]string{"registered", "reserved", "intent", "started", "exited", "abandoned", "unverified"}, j.Exec) ||
		!slices.Contains([]string{"", "succeeded", "failed", "stopped", "blocked", "abandoned"}, j.Outcome) ||
		!slices.Contains([]jobs.Wait{"", "researcher_input", "paused", "takeover", "budget_confirm"}, j.Waiting) {
		return nil, ErrRestricted
	}
	return map[string]any{"job_id": j.ID, "kind": j.Kind, "exec": j.Exec, "outcome": j.Outcome, "waiting": j.Waiting}, nil
}

// arguments returns what a model asked a tool to do, if it is still what the
// job is bound to.
func arguments(s *jobs.Store, j *jobs.Job) (json.RawMessage, error) {
	args := j.Args // Ariadne itself made a call without a turn
	if j.Parent != "" {
		asked, e := s.Get(j.Parent)
		if e != nil {
			return nil, ErrRestricted
		}
		_, turn, e := s.Turn(asked)
		i := slices.IndexFunc(turn.Response.ToolCalls, func(c jobs.ToolCall) bool { return c.ID == j.CallID })
		if e != nil || i < 0 {
			return nil, ErrRestricted
		}
		args = turn.Response.ToolCalls[i].Arguments
	}
	if hash(args) != j.ArgumentsSHA256 {
		return nil, ErrRestricted
	}
	return args, nil
}

// instruction returns the words that a job hands to an assistant or a service.
func instruction(s *jobs.Store, sha string, st *state) (json.RawMessage, error) {
	for _, r := range st.records {
		if r.SHA256 == sha {
			return readContent(s.Root, r)
		}
	}
	return nil, ErrRestricted
}

// risk describes a step that waits for a review: why it was stopped, and what
// this one step would do. The task around it is not part of that. The words of
// the author are checked like any text.
func (c *Catalog) risk(s *jobs.Store, id string, a Access, st *state) (any, error) {
	j, e := s.Get(id)
	if e != nil {
		return nil, ErrRestricted
	}
	if e = c.owned(s, j.TaskID, a); e != nil {
		return nil, e
	}
	var why struct {
		Job         string `json:"job_id"`
		Action      string `json:"action"`
		Evidence    string `json:"evidence"`
		Plan        string `json:"plan"`
		Alternative string `json:"alternative"`
	}
	b, e := s.Root.ReadFile("policy/risks/" + id + ".json")
	if e != nil || !uniqueJSON(b) || json.Unmarshal(b, &why) != nil || why.Job != id {
		return nil, ErrRestricted
	}
	out := map[string]any{"action": why.Action, "evidence": why.Evidence, "plan": why.Plan, "alternative": why.Alternative}
	switch j.Kind {
	case "tool_call":
		out["tool"] = j.Tool
		out["arguments"], e = arguments(s, j)
	case "assist":
		out["instruction"], e = instruction(s, j.InstructionSHA256, st)
	case "yuki":
		out["instruction"], e = instruction(s, j.ContextSHA256, st)
	}
	if e != nil {
		return nil, e
	}
	if j.Proposal != "" {
		if c.Proposal == nil {
			return nil, ErrRestricted
		}
		p, e := c.Proposal(j.Proposal)
		if e != nil || p.SHA256 != j.ContentSHA256 {
			return nil, ErrRestricted
		}
		out["proposal"] = p
	}
	raw, e := json.Marshal(out)
	return string(raw), e
}

const instructions = "只根據已核准的資料回答。可用工具：describe_run。"

func (c *Catalog) resolve(s *jobs.Store, ref Reference, a Access, sel selection, st *state) (any, error) {
	if ref.Kind == "copy" {
		if ref.ID != "" || ref.TaskID != "" {
			return nil, ErrRestricted
		}
		return c.copy(sel, ref.Seed, a.Level == "full")
	}
	if !identifier.MatchString(ref.ID) || ref.Seed != "" || ref.Kind != "input" && ref.TaskID != "" {
		return nil, ErrRestricted
	}
	switch ref.Kind {
	case "template":
		if ref.ID == "system" {
			return instructions, nil
		}
	case "input":
		if e := c.owned(s, ref.TaskID, a); e != nil {
			return nil, e
		}
		return Words(s, ref.TaskID, ref.ID)
	case "reply", "status":
		j, e := s.Get(ref.ID)
		if e != nil {
			return nil, ErrRestricted
		}
		if e = c.owned(s, j.TaskID, a); e != nil {
			return nil, e
		}
		if ref.Kind == "status" {
			return status(j)
		}
		return replyBody(s, j, a, sel, st)
	case "risk":
		return c.risk(s, ref.ID, a, st)
	case "published":
		old := st.records[ref.ID]
		if old.Kind != "publish" {
			return nil, ErrRestricted
		}
		if e := inherits(old, a, sel, false); e != nil {
			return nil, e
		}
		raw, e := readContent(s.Root, old)
		return json.RawMessage(raw), e
	}
	return nil, ErrRestricted
}

// Stage produces a single, ordered JSON array. The sender reads content.json
// verbatim after a successful delivery. One reference cannot add free text.
// Content that holds one of the secrets is refused before it is written.
func (c *Catalog) Stage(s *jobs.Store, id string, a Access, refs []Reference, secrets ...string) (Record, error) {
	return c.deliver(s, id, a, "stage", refs, func(st *state, sel selection) ([]byte, []aggregate, error) {
		if len(refs) == 0 {
			return nil, nil, ErrRestricted
		}
		var parts []any
		var visible, sequence []string
		var pieces []piece
		for _, ref := range refs {
			part, e := c.resolve(s, ref, a, sel, st)
			if e != nil {
				return nil, nil, e
			}
			parts = append(parts, part)
			switch v := part.(type) {
			case string:
				visible = append(visible, v)
				sequence = append(sequence, v)
				pieces = append(pieces, piece{v, []string{v}, true})
			case map[string]string:
				for _, name := range slices.Sorted(maps.Keys(v)) {
					visible = append(visible, name, v[name])
					sequence = append(sequence, v[name])
					pieces = append(pieces, piece{all: v[name], each: []string{v[name]}})
				}
			case json.RawMessage:
				// Published numbers were checked against the ledger. Only strings
				// participate in cross-reference text checks.
				fields, values, _ := inspectJSON(v)
				visible = append(visible, fields...)
				sequence = append(sequence, values...)
				joined := strings.Join(values, "")
				pieces = append(pieces, piece{all: joined, each: []string{joined}})
			default:
				raw, e := json.Marshal(v)
				if e != nil {
					return nil, nil, e
				}
				visible = append(visible, string(raw))
				if reply, ok := part.(response); ok {
					// Names and keys around an argument must not hide that its
					// text continues the previous reference.
					sequence = append(sequence, reply.Text)
					pieces = append(pieces, spoken(reply)...)
					for _, call := range reply.ToolCalls {
						_, values, _ := inspectJSON(call.Arguments)
						sequence = append(sequence, values...)
					}
				} else {
					sequence = append(sequence, string(raw))
					pieces = append(pieces, piece{all: string(raw), each: []string{string(raw)}})
				}
			}
		}
		body, e := json.Marshal(parts)
		if e != nil {
			return nil, nil, e
		}
		for _, v := range append(slices.Clone(visible), string(body)) {
			if slices.ContainsFunc(secrets, func(secret string) bool { return secret != "" && strings.Contains(v, secret) }) {
				return nil, nil, ErrRestricted
			}
		}
		for _, v := range visible {
			if c.inspect(sel, v, a.Level == "full") != nil {
				return body, nil, ErrRestricted
			}
		}
		if e = c.text(sel, strings.Join(sequence, ""), a.Level == "full"); e != nil {
			return body, nil, e
		}
		return body, nil, c.across(sel, pieces, a.Level == "full")
	})
}

// piece is one part of a delivery as its recipient can read it: everything in
// order, and each value alone. Prose is free text whose numbers were not
// checked against published results.
type piece struct {
	all   string
	each  []string
	prose bool
}

// spoken lists the text of a reply, then its calls with every name and value.
func spoken(r response) []piece {
	out := []piece{{r.Text, []string{r.Text}, true}}
	var calls piece
	for _, call := range r.ToolCalls {
		fields, _, _ := inspectJSON(call.Arguments)
		calls.each = append(append(calls.each, call.ID, call.Name), fields...)
	}
	if len(calls.each) > 0 {
		calls.all = strings.Join(calls.each, "")
		out = append(out, calls)
	}
	return out
}

// across finds originals and rows divided between neighbouring parts. Empty
// parts do not separate their neighbours.
func (c *Catalog) across(sel selection, list []piece, full bool) error {
	list = slices.DeleteFunc(list, func(p piece) bool { return p.all == "" })
	var all strings.Builder
	for i, p := range list {
		all.WriteString(p.all)
		if i == 0 {
			continue
		}
		before := list[i-1]
		for _, a := range before.each {
			for _, b := range p.each {
				if e := c.text(sel, a+b, full); e != nil {
					return e
				}
			}
		}
	}
	if e := c.text(sel, all.String(), full); e != nil {
		return e
	}
	for start := 0; start < len(list); start++ {
		end := start
		var run []string
		for ; end < len(list) && list[end].prose; end++ {
			run = append(run, list[end].all)
		}
		if len(run) > 1 {
			for _, gap := range []string{"", " "} {
				if e := c.inspect(sel, strings.Join(run, gap), full); e != nil {
					return e
				}
			}
		}
		start = end
	}
	return nil
}
