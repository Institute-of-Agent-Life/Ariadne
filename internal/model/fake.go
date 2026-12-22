package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptrace"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// fake replays a local script. Each request carries its turn, so a new process
// continues at the same place.
type fake struct{ Settings }

var ErrScript = errors.New("模型劇本不符")

type script struct {
	Turns []struct {
		Expect struct {
			Tools    []string `json:"tools"`
			Contains string   `json:"contains"`
		} `json:"expect"`
		Response *struct {
			Text      string          `json:"text"`
			ToolCalls []jobs.ToolCall `json:"tool_calls"`
			Usage     *struct {
				Input  *int64 `json:"input_tokens"`
				Output *int64 `json:"output_tokens"`
			} `json:"usage"`
			RequestID string `json:"request_id"`
			// Model is optional. A script without it reports the requested name.
			Model *string `json:"model"`
			Cut   bool    `json:"cut"`
		} `json:"response"`
		Fault struct {
			Disconnect bool  `json:"disconnect_after_send"`
			SlowMS     int64 `json:"slow_ms"`
		} `json:"fault"`
	} `json:"turns"`
}

func (f fake) read() (script, error) {
	var s script
	raw, e := os.ReadFile(f.Script)
	if e != nil {
		return s, fmt.Errorf("%w：無法讀取", ErrScript)
	}
	if !jobs.UniqueJSON(raw) || json.Unmarshal(raw, &s) != nil || len(s.Turns) == 0 {
		return s, fmt.Errorf("%w：格式無效", ErrScript)
	}
	return s, nil
}

func (f fake) Body(q Request) ([]byte, error) { return json.Marshal(q) }

func (f fake) Send(ctx context.Context, q Request) (Response, error) {
	s, e := f.read()
	if e != nil {
		return Response{}, e
	}
	if q.Turn < 0 || q.Turn >= len(s.Turns) {
		return Response{}, fmt.Errorf("%w：沒有第 %d 回合", ErrScript, q.Turn+1)
	}
	t := s.Turns[q.Turn]
	var names []string
	for _, x := range q.Tools {
		names = append(names, x.Name)
	}
	slices.Sort(names)
	slices.Sort(t.Expect.Tools)
	if !slices.Equal(names, t.Expect.Tools) {
		return Response{}, fmt.Errorf("%w：第 %d 回合的工具清單", ErrScript, q.Turn+1)
	}
	if t.Expect.Contains == "" || !strings.Contains(strings.Join(q.Messages, "\n"), t.Expect.Contains) {
		return Response{}, fmt.Errorf("%w：第 %d 回合缺少預期片段", ErrScript, q.Turn+1)
	}
	// A script has no transport that tells when the request is on its way.
	if on := httptrace.ContextClientTrace(ctx); on != nil && on.GetConn != nil {
		on.GetConn("script")
	}
	if t.Fault.Disconnect {
		return Response{}, ErrLost
	}
	if t.Fault.SlowMS > 0 {
		select {
		case <-ctx.Done():
			return Response{}, ErrLost
		case <-time.After(time.Duration(t.Fault.SlowMS) * time.Millisecond):
		}
	}
	if t.Response == nil {
		return Response{}, ErrLost
	}
	out := Response{Text: t.Response.Text, ToolCalls: []jobs.ToolCall{}, RequestID: t.Response.RequestID, Model: f.Model.Name, Cut: t.Response.Cut}
	if t.Response.Model != nil {
		out.Model = *t.Response.Model
	}
	for _, c := range t.Response.ToolCalls {
		c.Arguments = arguments(c.Arguments)
		out.ToolCalls = append(out.ToolCalls, c)
	}
	if u := t.Response.Usage; u != nil {
		out.Usage = total(u.Input, u.Output)
	}
	return out, nil
}

func (f fake) Probe(context.Context) (Probe, error) {
	if _, e := f.read(); e != nil {
		return Probe{}, e
	}
	return Probe{Handshake: true, Authenticated: true}, nil
}
