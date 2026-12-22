package jobs

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

func UniqueJSON(b []byte) bool {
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

type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}
type Response struct {
	Text      string     `json:"text"`
	ToolCalls []ToolCall `json:"tool_calls"`
}
type Turn struct {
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
	Response Response    `json:"response"`
	Usage    *int64      `json:"usage"`
	Redacted []Redaction `json:"redacted,omitempty"`
	Provider string      `json:"provider_request_id"`
	At       time.Time   `json:"at"`
}

type Redaction struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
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
		if fields[k] == nil || k != "usage" && string(fields[k]) == "null" {
			return nil
		}
	}
	return fields
}
func turnFields(b []byte) bool {
	names := "schema job_id task_id request_id context_id context_sha256 channel model response usage provider_request_id at"
	x := objectFields(b, names)
	if x == nil {
		x = objectFields(b, names+" redacted")
		var entries []json.RawMessage
		if x == nil || json.Unmarshal(x["redacted"], &entries) != nil {
			return false
		}
		for _, v := range entries {
			if objectFields(v, "reason count") == nil {
				return false
			}
		}
	}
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

// Turn checks the bound provider evidence before either recovery or disclosure.
func (s *Store) Turn(j *Job) ([]byte, Turn, error) {
	var t Turn
	if j.Kind != "model_turn" || !safe.MatchString(j.TaskID) || j.ID != ID(j.RequestID) {
		return nil, t, ErrUnverified
	}
	raw, e := s.Root.ReadFile("tasks/" + j.TaskID + "/turns/" + j.ID + ".json")
	if e != nil {
		return nil, t, e
	}
	if !UniqueJSON(raw) || !turnFields(raw) || json.Unmarshal(raw, &t) != nil ||
		t.Schema != "ariadne.turn/v1" || t.JobID != j.ID || t.TaskID != j.TaskID || t.RequestID != j.RequestID || t.ContextID != j.ContextID || t.ContextSHA256 != j.ContextSHA256 ||
		strings.TrimSpace(t.Provider) == "" || j.Accepted != "" && t.Provider != j.Accepted || t.Channel == "" || t.Model.Requested == "" || t.Model.Reported == "" || t.At.IsZero() || t.Usage != nil && *t.Usage < 0 ||
		j.Receipt != nil && (j.Receipt.JobID != j.ID || j.Receipt.ReplySHA256 != sum(raw)) {
		return nil, Turn{}, ErrUnverified
	}
	for _, c := range t.Response.ToolCalls {
		if c.ID == "" || c.Name == "" || len(c.Arguments) == 0 {
			return nil, Turn{}, ErrUnverified
		}
	}
	for _, v := range t.Redacted {
		if strings.TrimSpace(v.Reason) == "" || v.Count < 1 {
			return nil, Turn{}, ErrUnverified
		}
	}
	return raw, t, nil
}
func (s *Store) recoverTurn(j *Job) error {
	data, t, e := s.Turn(j)
	if e != nil {
		if j.Exec == "exited" {
			return nil
		}
		return s.lost(j)
	}
	if j.Exec == "intent" {
		// The work began after its grant, not at this later recovery.
		at, e := s.eventTime(j, "intent")
		if e != nil {
			return e
		}
		if e = s.acceptAt(j, t.Provider, at); e != nil {
			return e
		}
	}
	if j.Exec == "started" {
		j.Ended = t.At.UTC().Format(time.RFC3339Nano)
		if e = s.finish(j, &Receipt{JobID: j.ID, Outcome: "succeeded", ReplySHA256: sum(data)}); e != nil {
			return e
		}
	}
	if t.Usage == nil {
		return nil
	}
	if e = s.checkUsage(j, t.Provider, *t.Usage); e != nil {
		return e
	}
	return s.settle(j, t.Provider, *t.Usage)
}
