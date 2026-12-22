// Package model sends one complete, already checked request to a provider.
package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"`
}

// Request is everything a provider receives. An adapter adds only the fixed
// envelope of its protocol and never changes a message.
type Request struct {
	System   string   `json:"system"`
	Messages []string `json:"messages"`
	Tools    []Tool   `json:"tools"`
	// Turn counts the earlier replies. Only the scripted provider reads it.
	Turn int `json:"turn"`
}

type Response struct {
	Text      string
	ToolCalls []jobs.ToolCall
	// Usage is the sum of all reported tokens. Nil means not reported.
	Usage     *int64
	RequestID string
	// Model is the name in the reply, empty when the provider gave none.
	Model string
	// Cut reports a reply that the provider ended early, for example at the
	// token limit. What it says or asks for may be only a part.
	Cut bool
}

type Provider interface {
	// Body returns the exact bytes that Send delivers for this request.
	Body(Request) ([]byte, error)
	Send(context.Context, Request) (Response, error)
	// Probe costs nothing and sends no content.
	Probe(context.Context) (Probe, error)
}

type Probe struct {
	Handshake     bool
	Authenticated bool
	RequestID     string
}

// ErrLost means that the request may have been processed without a usable reply.
var ErrLost = errors.New("連線在取得完整回應前中斷")
var ErrSettings = errors.New("通道設定無效")

// StatusError is a complete refusal by the provider. The body is dropped,
// because it can repeat the request.
type StatusError struct {
	Code      int
	RequestID string
}

func (e *StatusError) Error() string { return fmt.Sprintf("供應方回應狀態 %d", e.Code) }

type Credential struct {
	Env  string `json:"env,omitempty"`
	File string `json:"file,omitempty"`
}

// Settings come from the researcher. Nothing is filled in from the environment.
type Settings struct {
	ID         string       `json:"id"`
	Provider   string       `json:"provider"`
	Endpoint   string       `json:"endpoint,omitempty"`
	Model      policy.Model `json:"model"`
	MaxTokens  int          `json:"max_tokens,omitempty"`
	Credential Credential   `json:"credential,omitzero"`
	Script     string       `json:"script,omitempty"`
}

var safe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)

func Load(file string) (Settings, error) {
	var s Settings
	raw, e := os.ReadFile(file)
	if e != nil {
		return s, e
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !jobs.UniqueJSON(raw) || d.Decode(&s) != nil {
		return Settings{}, ErrSettings
	}
	return s, s.check()
}

func (s Settings) check() error {
	fail := func(what string) error { return fmt.Errorf("%w：%s", ErrSettings, what) }
	if !safe.MatchString(s.ID) {
		return fail("id")
	}
	if m := s.Model; strings.TrimSpace(m.Vendor) == "" || strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Version) == "" {
		return fail("model 需要 vendor、name、version")
	}
	switch s.Provider {
	case "fake":
		if !filepath.IsAbs(s.Script) || s.Endpoint != "" || s.Credential != (Credential{}) {
			return fail("fake 只接受 script 的絕對路徑")
		}
	case "anthropic", "openai":
		if s.Script != "" || s.MaxTokens < 1 {
			return fail("需要 max_tokens，且不接受 script")
		}
		if (s.Credential.Env == "") == (s.Credential.File == "") {
			return fail("credential 需要 env 或 file 其中一項")
		}
		if _, e := endpoint(s.Endpoint); e != nil {
			return e
		}
	default:
		return fail("provider 只接受 anthropic、openai、fake")
	}
	return nil
}

// Destination names where the requests go. It is part of the executor identity.
func (s Settings) Destination() string {
	if s.Provider == "fake" {
		return s.Script
	}
	return s.Endpoint
}

// Secret reads the credential, so that the caller can keep it out of its files.
// A channel without one has none.
func (s Settings) Secret() (string, error) {
	if s.Credential == (Credential{}) {
		return "", nil
	}
	var raw string
	if s.Credential.Env != "" {
		raw = os.Getenv(s.Credential.Env)
	} else {
		f, e := os.Open(s.Credential.File)
		if e != nil {
			return "", fmt.Errorf("%w：無法讀取憑據檔", ErrSettings)
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, 1<<16))
		if e != nil {
			return "", fmt.Errorf("%w：無法讀取憑據檔", ErrSettings)
		}
		raw = string(b)
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\r\n\x00") {
		return "", fmt.Errorf("%w：指定的憑據來源沒有可用的值", ErrSettings)
	}
	return raw, nil
}

func Open(s Settings) (Provider, error) {
	if e := s.check(); e != nil {
		return nil, e
	}
	if s.Provider == "fake" {
		return fake{s}, nil
	}
	return newRemote(s)
}

// arguments keeps a call that is not one clean JSON value as a plain string.
// The schema check then refuses it, and the reply itself stays readable.
func arguments(raw []byte) json.RawMessage {
	raw = bytes.TrimSpace(raw)
	if !jobs.UniqueJSON(raw) || bytes.Equal(raw, []byte("null")) {
		raw, _ = json.Marshal(string(raw))
	}
	return raw
}

// total adds the reported parts. A missing part leaves the usage unknown.
func total(parts ...*int64) *int64 {
	var n int64
	for _, p := range parts {
		if p == nil || *p < 0 || n+*p < n {
			return nil
		}
		n += *p
	}
	return &n
}
