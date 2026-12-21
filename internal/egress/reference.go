package egress

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func uniqueJSON(b []byte) bool {
	if !utf8.Valid(b) || !json.Valid(b) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var value func() bool
	value = func() bool {
		tok, e := d.Token()
		if e != nil {
			return false
		}
		if _, ok := tok.(json.Delim); !ok {
			return true
		}
		seen := map[string]bool{}
		for d.More() {
			if tok == json.Delim('{') {
				k, e := d.Token()
				if e != nil || seen[k.(string)] {
					return false
				}
				seen[k.(string)] = true
			}
			if !value() {
				return false
			}
		}
		_, e = d.Token()
		return e == nil
	}
	return value()
}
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
	var id string
	e := s.Locked(func() error {
		if _, e := taskFor(s, task); e != nil || by == "" || text == "" || !utf8.ValidString(text) {
			return ErrRestricted
		}
		b, e := json.Marshal(input{"ariadne.task-input/v1", task, by, text, time.Now().UTC()})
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

type call struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}
type response struct {
	Text      string `json:"text"`
	ToolCalls []call `json:"tool_calls"`
}
type turn struct {
	Schema        string `json:"schema"`
	JobID         string `json:"job_id"`
	TaskID        string `json:"task_id"`
	RequestID     string `json:"request_id"`
	ContextID     string `json:"context_id"`
	ContextSHA256 string `json:"context_sha256"`
	Channel       string `json:"channel"`
	Model         struct {
		Requested string `json:"requested"`
		Reported  string `json:"reported"`
	} `json:"model"`
	Response response        `json:"response"`
	Usage    json.RawMessage `json:"usage"`
	Provider string          `json:"provider_request_id"`
	At       time.Time       `json:"at"`
}

func inherits(old Record, a Access, sel selection, reply bool) bool {
	if !old.Passed || old.Study != a.Study || old.Recipient != a.Recipient {
		return false
	}
	switch old.Level {
	case "summary":
		return reply || a.Level != "full"
	case "excerpt":
		return a.Level == "excerpt" && old.Selection == a.Selection && old.SelectionSHA256 == sel.digest
	case "full":
		return reply && a.Level == "full"
	}
	return false
}

// encoding/json also accepts case-insensitive matches. A turn is a
// closed wire format, including the embedded model and tool calls.
func objectFields(b []byte, names string) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	want := strings.Fields(names)
	if json.Unmarshal(b, &fields) != nil || len(fields) != len(want) {
		return nil
	}
	for _, k := range want {
		if fields[k] == nil || string(fields[k]) == "null" {
			return nil
		}
	}
	return fields
}
func turnFields(b []byte) bool {
	x := objectFields(b, "schema job_id task_id request_id context_id context_sha256 channel model response usage provider_request_id at")
	if x == nil || objectFields(x["model"], "requested reported") == nil {
		return false
	}
	response := objectFields(x["response"], "text tool_calls")
	var calls []json.RawMessage
	if response == nil || json.Unmarshal(response["tool_calls"], &calls) != nil {
		return false
	}
	for _, raw := range calls {
		if objectFields(raw, "id name arguments") == nil {
			return false
		}
	}
	return true
}

func replyBody(s *jobs.Store, j *jobs.Job, a Access, sel selection, st *state) (response, error) {
	var t turn
	bad := func() (response, error) { return response{}, ErrRestricted }
	ctx := st.records[j.ContextID]
	if j.Kind != "model_turn" || j.Executor != a.Recipient || j.Accepted == "" || j.Receipt == nil || j.Receipt.JobID != j.ID || !inherits(ctx, a, sel, true) || j.ContextSHA256 != ctx.SHA256 {
		return bad()
	}
	if _, e := readContent(s.Root, ctx); e != nil {
		return bad()
	}
	b, e := s.Root.ReadFile("tasks/" + j.TaskID + "/turns/" + j.ID + ".json")
	if e != nil || hash(b) != j.Receipt.ReplySHA256 || strict(b, &t) != nil || !turnFields(b) ||
		t.Schema != "ariadne.turn/v1" || t.JobID != j.ID || t.RequestID != j.RequestID || t.TaskID != j.TaskID ||
		t.ContextID != j.ContextID || t.ContextSHA256 != j.ContextSHA256 || t.Channel != ctx.Channel ||
		t.Provider != j.Accepted || t.At.IsZero() || t.Model.Requested == "" || t.Model.Reported == "" {
		return bad()
	}
	for _, call := range t.Response.ToolCalls {
		if call.ID == "" || call.Name == "" || len(call.Arguments) == 0 {
			return bad()
		}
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
		task, e := taskFor(s, ref.TaskID)
		if e != nil || task.Study != a.Study {
			return nil, ErrRestricted
		}
		var x input
		b, e := s.Root.ReadFile("tasks/" + ref.TaskID + "/inputs/" + ref.ID + ".json")
		if e == nil && ref.ID == "in-"+hash(b)[:32] && strict(b, &x) == nil && x.Schema == "ariadne.task-input/v1" && x.TaskID == ref.TaskID && x.By != "" && !x.At.IsZero() {
			return x.Text, nil
		}
	case "reply", "status":
		j, e := s.Get(ref.ID)
		if e != nil {
			return nil, ErrRestricted
		}
		task, e := taskFor(s, j.TaskID)
		if e != nil || task.Study != a.Study {
			return nil, ErrRestricted
		}
		if ref.Kind == "status" {
			return status(j)
		}
		return replyBody(s, j, a, sel, st)
	case "published":
		old := st.records[ref.ID]
		if old.Kind != "publish" || !inherits(old, a, sel, false) {
			return nil, ErrRestricted
		}
		raw, e := readContent(s.Root, old)
		return json.RawMessage(raw), e
	}
	return nil, ErrRestricted
}

// Stage produces a single, ordered JSON array. The sender reads content.json
// verbatim after a successful delivery. One reference cannot add free text.
func (c *Catalog) Stage(s *jobs.Store, id string, a Access, refs []Reference) (Record, error) {
	return c.deliver(s, id, a, "stage", refs, func(st *state, sel selection) ([]byte, []aggregate, error) {
		if len(refs) == 0 {
			return nil, nil, ErrRestricted
		}
		var parts []any
		var visible, sequence []string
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
			case map[string]string:
				for _, name := range slices.Sorted(maps.Keys(v)) {
					visible = append(visible, name, v[name])
					sequence = append(sequence, v[name])
				}
			case json.RawMessage:
				// Published numbers were checked against the ledger. Only strings
				// participate in cross-reference text checks.
				fields, _ := inspectJSON(v)
				visible = append(visible, fields...)
				sequence = append(sequence, fields...)
			default:
				raw, e := json.Marshal(v)
				if e != nil {
					return nil, nil, e
				}
				visible = append(visible, string(raw))
				if reply, ok := part.(response); ok {
					sequence = append(sequence, reply.Text)
				} else {
					sequence = append(sequence, string(raw))
				}
			}
		}
		body, e := json.Marshal(parts)
		if e != nil {
			return nil, nil, e
		}
		for _, v := range visible {
			if c.inspect(sel, v, a.Level == "full") != nil {
				return body, nil, ErrRestricted
			}
		}
		if e = c.text(sel, strings.Join(sequence, ""), a.Level == "full"); e != nil {
			return body, nil, e
		}
		return body, nil, nil
	})
}
