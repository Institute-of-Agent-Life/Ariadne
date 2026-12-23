package yuki

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Changing the namespace would give running work a second identity.
var namespace = [16]byte{0x5b, 0x0e, 0x6a, 0x1c, 0x92, 0x4d, 0x4f, 0x37, 0x8a, 0x61, 0xd3, 0x7c, 0x20, 0xb9, 0x45, 0xee}

func uuid5(space [16]byte, name string) string {
	h := sha1.Sum(append(space[:], name...))
	h[6] = h[6]&0x0f | 0x50
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

// RequestID is the only request id that a job ever uses.
func RequestID(job string) string { return uuid5(namespace, job) }

// CancelID names the command by which one decision cancels one revision of one
// Work.
func CancelID(job, work string, revision int64, decision string) string {
	return uuid5(namespace, job+"\n"+work+"\n"+strconv.FormatInt(revision, 10)+"\n"+decision)
}

// canonical writes sorted keys, ASCII escapes and no spaces. A fraction has no
// agreed spelling across languages, so it is refused.
func canonical(raw []byte) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if !jobs.UniqueJSON(raw) || d.Decode(&v) != nil {
		return nil, jobs.ErrUnverified
	}
	var out bytes.Buffer
	var write func(any) error
	write = func(v any) error {
		switch x := v.(type) {
		case string:
			quote(&out, x)
		case json.Number:
			n, e := strconv.ParseInt(x.String(), 10, 64)
			if e != nil {
				return fmt.Errorf("%w: 無法規範化數值", jobs.ErrUnverified)
			}
			out.WriteString(strconv.FormatInt(n, 10))
		case []any:
			out.WriteByte('[')
			for i, item := range x {
				if i > 0 {
					out.WriteByte(',')
				}
				if e := write(item); e != nil {
					return e
				}
			}
			out.WriteByte(']')
		case map[string]any:
			out.WriteByte('{')
			for i, k := range slices.Sorted(maps.Keys(x)) {
				if i > 0 {
					out.WriteByte(',')
				}
				quote(&out, k)
				out.WriteByte(':')
				if e := write(x[k]); e != nil {
					return e
				}
			}
			out.WriteByte('}')
		case bool:
			out.WriteString(strconv.FormatBool(x))
		default:
			out.WriteString("null")
		}
		return nil
	}
	if e := write(v); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}
func quote(out *bytes.Buffer, s string) {
	short := map[rune]string{'"': `\"`, '\\': `\\`, '\n': `\n`, '\r': `\r`, '\t': `\t`, '\b': `\b`, '\f': `\f`}
	out.WriteByte('"')
	for _, r := range s {
		if e, ok := short[r]; ok {
			out.WriteString(e)
		} else if r >= ' ' && r <= '~' {
			out.WriteRune(r)
		} else if r > 0xffff {
			a, b := utf16.EncodeRune(r)
			fmt.Fprintf(out, `\u%04x\u%04x`, a, b)
		} else {
			fmt.Fprintf(out, `\u%04x`, r)
		}
	}
	out.WriteByte('"')
}

// PayloadHash covers the operation, its target and the payload. An empty
// target stands for null.
func PayloadHash(operation, target string, payload json.RawMessage) (string, error) {
	var to any
	if target != "" {
		to = target
	}
	raw, e := json.Marshal([]any{operation, to, payload})
	if e != nil {
		return "", e
	}
	b, e := canonical(raw)
	if e != nil {
		return "", e
	}
	return digest(b), nil
}

type payload struct {
	Attachments []json.RawMessage `json:"attachments"`
	Text        string            `json:"text"`
}
type AgentTarget struct {
	DeviceID     string `json:"device_id"`
	InstanceID   string `json:"instance_id"`
	InputVersion string `json:"input_version"`
}

// Me is the identity that the service attaches to the entry.
type Me struct {
	PersonID        string `json:"person_id"`
	RequestPersonID string `json:"request_person_id"`
	Entry           string `json:"binding_id"`
	Conversation    string `json:"conversation_id"`
}

// Evidence is one step of channel access. The caller stores it.
type Evidence struct {
	Step    string    `json:"step"`
	At      time.Time `json:"at"`
	Origin  string    `json:"origin"`
	Request string    `json:"request"`
	SHA256  string    `json:"sha256"`
}
type Connection struct {
	Evidence []Evidence
	Me       Me
	Executor policy.Executor
}

func (c *Client) executor(me Me) policy.Executor {
	unknown := policy.Model{Vendor: "unknown", Name: "unknown", Version: "unknown"}
	return policy.Executor{Kind: "yuki", Tool: policy.Tool{Name: "yuki", Version: "client/v1", Path: c.origin}, Model: unknown,
		DeviceID: c.device, InstanceID: c.instance, Workdir: "conversation:" + me.Conversation,
		Destinations: []string{c.origin, "entry:" + me.Entry, "person:" + me.PersonID, "requester:" + me.RequestPersonID}}
}

// Connect reads the current identity. After a failure the evidence still lists
// the steps that were reached.
func (c *Client) Connect(ctx context.Context) (Connection, error) {
	const path = "/client/v1/me"
	var out Connection
	code, raw, e := c.exchange(ctx, http.MethodGet, path, nil)
	reached := func(step string) {
		out.Evidence = append(out.Evidence, Evidence{step, time.Now().UTC(), c.origin, "GET " + path, digest(raw)})
	}
	if code != 0 {
		reached("found")
	}
	if e != nil {
		return out, e
	}
	o, e := c.decode(code, raw)
	if e != nil {
		if r, ok := e.(*Refusal); ok && r.Code != "" {
			reached("handshake")
		}
		return out, e
	}
	me := Me{o.id("person_id"), o.id("request_person_id"), o.id("binding_id"), o.id("conversation_id")}
	if *o.err != nil {
		return out, *o.err
	}
	reached("handshake")
	if me.Entry != c.entry {
		return out, fmt.Errorf("%w: 入口不符", jobs.ErrUnverified)
	}
	reached("authenticated")
	out.Me, out.Executor = me, c.executor(me)
	return out, nil
}

type Work struct {
	ID       string `json:"work_id"`
	State    string `json:"state"`
	Revision int64  `json:"revision"`
	Reason   string `json:"reason,omitempty"`
	Active   bool   `json:"active"`
}

func readWork(o *object) Work {
	return Work{o.id("work_id"), o.id("state"), o.number("revision"), o.nullable("reason"), o.flag("active")}
}

// distinct drops repeats. Copies that differ all stay.
func distinct(list []Work) []Work {
	var out []Work
	for _, w := range list {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

type snapshot struct {
	operation, target, hash, agent string
	turn, outcome, disposition     string
	works                          []Work
	adopted                        *Work
}

func (c *Client) request(ctx context.Context, uuid string) (snapshot, error) {
	var s snapshot
	o, e := c.call(ctx, http.MethodGet, "/client/v1/requests/"+uuid, nil)
	if e != nil {
		return s, e
	}
	s.operation, s.target, s.hash = o.text("operation"), o.nullable("target"), o.text("payload_hash")
	if b, e := canonical(o.fields["agent_target"]); e == nil {
		s.agent = string(b)
	} else {
		o.fail("agent_target")
	}
	turn := o.child("turn")
	s.turn, s.outcome, s.disposition = turn.text("state"), turn.nullable("outcome"), o.text("input_disposition")
	for _, w := range o.list("works") {
		s.works = append(s.works, readWork(w))
	}
	if !o.null("adopted_work") {
		w := readWork(o.child("adopted_work"))
		s.adopted = &w
	}
	ended := s.turn == "ended" && slices.Contains([]string{"reply", "silent", "failed"}, s.outcome)
	if !ended && !(slices.Contains([]string{"running", "unknown"}, s.turn) && s.outcome == "") {
		o.fail("turn")
	}
	if !slices.Contains([]string{"open", "sending", "withdrawn"}, s.disposition) {
		o.fail("input_disposition")
	}
	// Two different entries for one Work leave its state undecided.
	s.works = distinct(s.works)
	seen := map[string]bool{}
	for _, w := range s.works {
		if seen[w.ID] {
			o.fail("works")
		}
		seen[w.ID] = true
	}
	// A Work is either created by the request or adopted by it.
	if s.adopted != nil && seen[s.adopted.ID] {
		o.fail("adopted_work")
	}
	return s, *o.err
}

func segment(s string) string { return url.PathEscape(s) }

func submission(y *jobs.YukiBinding) (string, map[string]any, error) {
	var p payload
	if json.Unmarshal(y.Payload, &p) != nil || p.Attachments == nil {
		return "", nil, jobs.ErrUnverified
	}
	if h, e := PayloadHash(y.Operation, y.Target, y.Payload); e != nil || h != y.PayloadHash {
		return "", nil, jobs.ErrUnverified
	}
	path := "/client/v1/messages"
	if y.Operation == "work_input" {
		path = "/client/v1/works/" + segment(y.Target) + "/inputs"
	}
	return path, map[string]any{"text": p.Text, "attachments": p.Attachments, "agent_target": y.AgentTarget}, nil
}

type receipt struct {
	event, conversation string
	replay              bool
}

func (c *Client) submit(ctx context.Context, uuid string, y *jobs.YukiBinding) (receipt, error) {
	path, body, e := submission(y)
	if e != nil {
		return receipt{}, e
	}
	body["request_id"] = uuid
	o, e := c.call(ctx, http.MethodPost, path, body)
	if e != nil {
		return receipt{}, e
	}
	r := receipt{o.id("event_id"), o.id("conversation_id"), o.flag("replay")}
	return r, *o.err
}

func (c *Client) cancel(ctx context.Context, work, uuid string, revision int64) error {
	_, e := c.call(ctx, http.MethodPost, "/client/v1/works/"+segment(work)+"/cancel", map[string]any{"request_id": uuid, "expected_revision": revision})
	return e
}

type artifact struct{ id, sha256 string }

func (c *Client) work(ctx context.Context, id string) (Work, *artifact, error) {
	o, e := c.call(ctx, http.MethodGet, "/client/v1/works/"+segment(id), nil)
	if e != nil {
		return Work{}, nil, e
	}
	w := readWork(o)
	if w.ID != id {
		o.fail("work_id")
	}
	if _, ok := o.fields["artifact"]; !ok || o.null("artifact") {
		return w, nil, *o.err
	}
	a := o.child("artifact")
	ref := &artifact{a.id("id"), a.id("sha256")}
	return w, ref, *o.err
}

// operations lists the external operations that the steps name.
func (c *Client) operations(ctx context.Context, work string) ([]string, error) {
	o, e := c.call(ctx, http.MethodGet, "/client/v1/works/"+segment(work)+"/steps", nil)
	if e != nil {
		return nil, e
	}
	var out []string
	for _, step := range o.list("steps") {
		if _, ok := step.fields["operation_id"]; ok && !step.null("operation_id") {
			if id := step.id("operation_id"); !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out, *o.err
}

func (c *Client) operation(ctx context.Context, id string) (string, AgentTarget, error) {
	o, e := c.call(ctx, http.MethodGet, "/agents/v1/operations/"+segment(id), nil)
	if e != nil {
		return "", AgentTarget{}, e
	}
	got := o.id("operation_id")
	return got, AgentTarget{o.id("device_id"), o.id("instance_id"), o.id("input_version")}, *o.err
}

func (c *Client) artifact(ctx context.Context, a artifact) (string, error) {
	o, e := c.call(ctx, http.MethodGet, "/client/v1/artifacts/"+segment(a.id)+"?version="+url.QueryEscape(a.sha256), nil)
	if e != nil {
		return "", e
	}
	s := o.text("content")
	return digest([]byte(s)), *o.err
}

// Event is a message of a conversation. PersonID is empty when the service
// does not name the author. The page's own claims of origin are not read.
type Event struct {
	ID, Direction, PersonID, Text string
}

func (c *Client) page(ctx context.Context, conversation string, q url.Values) ([]*object, *error, error) {
	path := "/client/v1/conversations/" + segment(conversation) + "/events"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	o, e := c.call(ctx, http.MethodGet, path, nil)
	if e != nil {
		return nil, nil, e
	}
	list := o.list("events")
	return list, o.err, *o.err
}

// PageSize is the largest page that the service returns.
const PageSize = 50

// Events reads one page after the given event id.
func (c *Client) Events(ctx context.Context, conversation, after string) ([]Event, error) {
	if !identifier.MatchString(conversation) || after != "" && !identifier.MatchString(after) {
		return nil, ErrChannel
	}
	q := url.Values{"limit": {strconv.Itoa(PageSize)}}
	if after != "" {
		q.Set("after", after)
	}
	list, bad, e := c.page(ctx, conversation, q)
	if e != nil {
		return nil, e
	}
	if len(list) > PageSize {
		return nil, fmt.Errorf("%w: 事件頁過長", jobs.ErrUnverified)
	}
	out := make([]Event, len(list))
	for i, o := range list {
		out[i] = Event{ID: o.id("event_id"), Direction: o.text("direction")}
		if out[i].Direction != "inbound" {
			continue
		}
		out[i].Text = o.text("text")
		if _, ok := o.fields["person_id"]; ok {
			out[i].PersonID = o.nullable("person_id")
		}
	}
	return out, *bad
}

func (c *Client) workEvents(ctx context.Context, conversation string) ([]Work, error) {
	list, bad, e := c.page(ctx, conversation, nil)
	if e != nil {
		return nil, e
	}
	var out []Work
	for _, o := range list {
		if _, ok := o.fields["work_id"]; ok {
			out = append(out, readWork(o))
		}
	}
	return out, *bad
}

func sameTarget(a string, b json.RawMessage) bool {
	x, e := canonical(b)
	return e == nil && strings.TrimSpace(a) == string(x)
}
