package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

const replyLimit = 16 << 20

// endpoint accepts https anywhere and plain http on this machine only.
func endpoint(raw string) (*url.URL, error) {
	bad := fmt.Errorf("%w：endpoint 需為 https，明文 http 只限本機回環", ErrSettings)
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, bad
	}
	if u.Scheme == "https" {
		return u, nil
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "http" || u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, bad
	}
	return u, nil
}

// wire is the part of each protocol that differs.
type wire interface {
	path() string
	header(http.Header, string)
	encode(Settings, Request) any
	decode([]byte) (Response, bool)
	requestID() string
}

type remote struct {
	Settings
	wire
	base   *url.URL
	secret string
	client *http.Client
}

func newRemote(s Settings) (Provider, error) {
	base, e := endpoint(s.Endpoint)
	if e != nil {
		return nil, e
	}
	secret, e := s.secret()
	if e != nil {
		return nil, e
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	if base.Scheme == "http" {
		// A name such as localhost is checked again after it is resolved.
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, e := net.SplitHostPort(address)
			if ip := net.ParseIP(host); e != nil || ip == nil || !ip.IsLoopback() {
				return ErrSettings
			}
			return nil
		}
	}
	r := &remote{Settings: s, base: base, secret: secret, client: &http.Client{
		// No proxy from the environment. No redirect ever sees the secret.
		// Without idle connections the transport has nothing to send twice.
		Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 15 * time.Second, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
	r.wire = anthropic{}
	if s.Provider == "openai" {
		r.wire = openai{}
	}
	return r, nil
}

// scrub removes the credential from anything that a service sends back.
func (r *remote) scrub(s string) string { return strings.ReplaceAll(s, r.secret, "[已隐去]") }

// scrubJSON also finds a credential behind escapes.
func (r *remote) scrubJSON(raw json.RawMessage) json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return raw
	}
	plain, _ := json.Marshal(v)
	quoted, _ := json.Marshal(r.secret)
	next := bytes.ReplaceAll(plain, quoted[1:len(quoted)-1], []byte("[已隐去]"))
	if bytes.Equal(next, plain) {
		return raw
	}
	return next
}

func (r *remote) Body(q Request) ([]byte, error) { return json.Marshal(r.encode(r.Settings, q)) }

func (r *remote) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, e := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(r.base.String(), "/")+path, bytes.NewReader(body))
	if e != nil {
		return nil, ErrSettings
	}
	r.header(req.Header, r.secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return r.client.Do(req)
}

// Send reports no detail of a transport error. It can name hosts or headers.
func (r *remote) Send(ctx context.Context, q Request) (Response, error) {
	body, e := r.Body(q)
	if e != nil {
		return Response{}, ErrLost
	}
	resp, e := r.do(ctx, http.MethodPost, r.path(), body)
	if e != nil {
		return Response{}, ErrLost
	}
	defer resp.Body.Close()
	id := r.scrub(resp.Header.Get(r.requestID()))
	if resp.StatusCode != http.StatusOK {
		return Response{}, &StatusError{Code: resp.StatusCode, RequestID: id}
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, replyLimit+1))
	if e != nil || len(raw) > replyLimit {
		return Response{}, ErrLost
	}
	out, ok := r.decode(raw)
	if !ok {
		return Response{}, ErrLost
	}
	out.RequestID, out.Text, out.Model = id, r.scrub(out.Text), r.scrub(out.Model)
	for i, c := range out.ToolCalls {
		out.ToolCalls[i] = jobs.ToolCall{ID: r.scrub(c.ID), Name: r.scrub(c.Name), Arguments: r.scrubJSON(c.Arguments)}
	}
	return out, nil
}

// Probe lists the models. Both protocols answer that without a charge.
func (r *remote) Probe(ctx context.Context) (Probe, error) {
	resp, e := r.do(ctx, http.MethodGet, "/v1/models", nil)
	if e != nil {
		if errors.Is(e, context.Canceled) {
			return Probe{}, context.Canceled
		}
		return Probe{}, ErrLost
	}
	defer resp.Body.Close()
	return Probe{Handshake: true, Authenticated: resp.StatusCode == http.StatusOK, RequestID: r.scrub(resp.Header.Get(r.requestID()))}, nil
}

type textPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func userParts(q Request) []textPart {
	parts := []textPart{}
	for _, m := range q.Messages {
		parts = append(parts, textPart{"text", m})
	}
	return parts
}

// cut knows the reasons that end a whole reply. Any other one that is given
// leaves the reply incomplete.
func cut(reason string, whole ...string) bool {
	return reason != "" && !slices.Contains(whole, reason)
}

type anthropic struct{}

func (anthropic) path() string      { return "/v1/messages" }
func (anthropic) requestID() string { return "Request-Id" }
func (anthropic) header(h http.Header, secret string) {
	h.Set("X-Api-Key", secret)
	h.Set("Anthropic-Version", "2023-06-01")
}
func (anthropic) encode(s Settings, q Request) any {
	type tool struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Schema      json.RawMessage `json:"input_schema"`
	}
	type message struct {
		Role    string     `json:"role"`
		Content []textPart `json:"content"`
	}
	body := struct {
		Model     string    `json:"model"`
		MaxTokens int       `json:"max_tokens"`
		System    string    `json:"system"`
		Messages  []message `json:"messages"`
		Tools     []tool    `json:"tools"`
	}{Model: s.Model.Name, MaxTokens: s.MaxTokens, System: q.System, Messages: []message{{"user", userParts(q)}}, Tools: []tool{}}
	for _, t := range q.Tools {
		body.Tools = append(body.Tools, tool(t))
	}
	return body
}
func (anthropic) decode(raw []byte) (Response, bool) {
	var x struct {
		Type    string `json:"type"`
		Model   string `json:"model"`
		Stop    string `json:"stop_reason"`
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		Usage *struct {
			Input  *int64 `json:"input_tokens"`
			Output *int64 `json:"output_tokens"`
			Write  int64  `json:"cache_creation_input_tokens"`
			Read   int64  `json:"cache_read_input_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &x) != nil || x.Type != "message" || x.Content == nil {
		return Response{}, false
	}
	out := Response{Model: x.Model, ToolCalls: []jobs.ToolCall{}, Cut: cut(x.Stop, "end_turn", "tool_use", "stop_sequence")}
	for _, c := range x.Content {
		switch c.Type {
		case "text":
			out.Text += c.Text
		case "tool_use":
			out.ToolCalls = append(out.ToolCalls, jobs.ToolCall{ID: c.ID, Name: c.Name, Arguments: arguments(c.Input)})
		}
	}
	if u := x.Usage; u != nil {
		out.Usage = total(u.Input, u.Output, &u.Write, &u.Read)
	}
	return out, true
}

type openai struct{}

func (openai) path() string                        { return "/v1/chat/completions" }
func (openai) requestID() string                   { return "X-Request-Id" }
func (openai) header(h http.Header, secret string) { h.Set("Authorization", "Bearer "+secret) }
func (openai) encode(s Settings, q Request) any {
	type function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Schema      json.RawMessage `json:"parameters"`
	}
	type tool struct {
		Type     string   `json:"type"`
		Function function `json:"function"`
	}
	type message struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	body := struct {
		Model     string    `json:"model"`
		MaxTokens int       `json:"max_completion_tokens"`
		Messages  []message `json:"messages"`
		Tools     []tool    `json:"tools"`
	}{Model: s.Model.Name, MaxTokens: s.MaxTokens, Messages: []message{{"system", q.System}, {"user", userParts(q)}}, Tools: []tool{}}
	for _, t := range q.Tools {
		body.Tools = append(body.Tools, tool{"function", function(t)})
	}
	return body
}
func (openai) decode(raw []byte) (Response, bool) {
	var x struct {
		Model   string `json:"model"`
		Choices []struct {
			Stop    string `json:"finish_reason"`
			Message *struct {
				Content *string `json:"content"`
				Calls   []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			Input  *int64 `json:"prompt_tokens"`
			Output *int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &x) != nil || len(x.Choices) != 1 || x.Choices[0].Message == nil {
		return Response{}, false
	}
	m := x.Choices[0].Message
	out := Response{Model: x.Model, ToolCalls: []jobs.ToolCall{}, Cut: cut(x.Choices[0].Stop, "stop", "tool_calls")}
	if m.Content != nil {
		out.Text = *m.Content
	}
	for _, c := range m.Calls {
		out.ToolCalls = append(out.ToolCalls, jobs.ToolCall{ID: c.ID, Name: c.Function.Name, Arguments: arguments([]byte(c.Function.Arguments))})
	}
	if u := x.Usage; u != nil {
		out.Usage = total(u.Input, u.Output)
	}
	return out, true
}
