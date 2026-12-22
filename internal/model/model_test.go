package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

const secret = "synthetic-credential-7f3a"

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

// open returns an adapter whose credential comes from a file.
func open(t *testing.T, kind, url string) Provider {
	t.Helper()
	file := t.TempDir() + "/credential"
	must(t, os.WriteFile(file, []byte(secret+"\n"), 0600))
	p, e := Open(Settings{ID: "remote", Provider: kind, Endpoint: url, Model: policy.Model{Vendor: "synthetic", Name: "model-a", Version: "1"}, MaxTokens: 64, Credential: Credential{File: file}})
	must(t, e)
	return p
}

var request = Request{System: "rules", Messages: []string{"notes", `["content <&> 中文"]`}, Tools: []Tool{{"note", "records", json.RawMessage(`{"type":"object"}`)}}}

type call struct {
	method, path string
	header       http.Header
	body         []byte
}

func server(t *testing.T, status int, reply string) (*httptest.Server, *[]call) {
	t.Helper()
	var calls []call
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.Path, r.Header.Clone(), b})
		w.Header().Set("Request-Id", "req-1")
		w.Header().Set("X-Request-Id", "req-1")
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	t.Cleanup(s.Close)
	return s, &calls
}

func TestWire(t *testing.T) {
	for _, c := range []struct {
		kind, path, header, value, body, reply string
		usage                                  int64
	}{
		{"anthropic", "/v1/messages", "X-Api-Key", secret,
			`{"model":"model-a","max_tokens":64,"system":"rules","messages":[{"role":"user","content":[{"type":"text","text":"notes"},{"type":"text","text":"[\"content <&> 中文\"]"}]}],"tools":[{"name":"note","description":"records","input_schema":{"type":"object"}}]}`,
			`{"id":"msg","type":"message","role":"assistant","model":"model-a","content":[{"type":"text","text":"a"},{"type":"tool_use","id":"call-1","name":"note","input":{"text":"x"}},{"type":"text","text":"b"}],"stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":4,"cache_read_input_tokens":5}}`, 12},
		{"openai", "/v1/chat/completions", "Authorization", "Bearer " + secret,
			`{"model":"model-a","max_completion_tokens":64,"messages":[{"role":"system","content":"rules"},{"role":"user","content":[{"type":"text","text":"notes"},{"type":"text","text":"[\"content <&> 中文\"]"}]}],"tools":[{"type":"function","function":{"name":"note","description":"records","parameters":{"type":"object"}}}]}`,
			`{"id":"c","object":"chat.completion","model":"model-a","choices":[{"index":0,"message":{"role":"assistant","content":"ab","tool_calls":[{"id":"call-1","type":"function","function":{"name":"note","arguments":"{\"text\":\"x\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`, 7},
	} {
		t.Run(c.kind, func(t *testing.T) {
			s, calls := server(t, 200, c.reply)
			p := open(t, c.kind, s.URL+"/")
			got, e := p.Send(context.Background(), request)
			must(t, e)
			want := Response{Text: "ab", ToolCalls: []jobs.ToolCall{{ID: "call-1", Name: "note", Arguments: json.RawMessage(`{"text":"x"}`)}}, Usage: &c.usage, RequestID: "req-1", Model: "model-a"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%+v", got)
			}
			if len(*calls) != 1 {
				t.Fatal(len(*calls))
			}
			sent := (*calls)[0]
			body, e := p.Body(request)
			must(t, e)
			if sent.method != "POST" || sent.path != c.path || sent.header.Get(c.header) != c.value || string(sent.body) != string(body) {
				t.Fatalf("%+v", sent)
			}
			var x, y any
			must(t, json.Unmarshal(sent.body, &x))
			must(t, json.Unmarshal([]byte(c.body), &y))
			if !reflect.DeepEqual(x, y) {
				t.Fatalf("%s", sent.body)
			}
			if strings.Contains(string(sent.body), secret) {
				t.Fatal("credential in the body")
			}
			pr, e := p.Probe(context.Background())
			must(t, e)
			if pr != (Probe{true, true, "req-1"}) || (*calls)[1].method != "GET" || (*calls)[1].path != "/v1/models" {
				t.Fatal(pr, (*calls)[1])
			}
		})
	}
}

// A service that repeats the credential does not get it into a record.
func TestEchoedCredential(t *testing.T) {
	escaped := strings.Replace(secret, "s", `\u0073`, 1)
	for kind, reply := range map[string]string{
		"anthropic": `{"type":"message","model":"` + secret + `","content":[{"type":"text","text":"` + escaped + `"},{"type":"tool_use","id":"` + secret + `","name":"` + secret + `","input":{"text":"` + escaped + `","n":12345678901234567890}}]}`,
		"openai":    `{"model":"` + secret + `","choices":[{"message":{"content":"` + escaped + `","tool_calls":[{"id":"` + secret + `","type":"function","function":{"name":"` + secret + `","arguments":"{\"text\":\"` + secret + `\",\"n\":12345678901234567890}"}}]}}]}`,
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Request-Id", secret+"-1")
			w.Header().Set("X-Request-Id", secret+"-1")
			io.WriteString(w, reply)
		}))
		p := open(t, kind, s.URL)
		got, e := p.Send(context.Background(), request)
		must(t, e)
		found, e := p.Probe(context.Background())
		must(t, e)
		s.Close()
		raw, e := json.Marshal([]any{got, found})
		must(t, e)
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "0073") || !strings.Contains(string(raw), "12345678901234567890") || len(got.ToolCalls) != 1 {
			t.Error(kind, string(raw))
		}
	}
}

func TestPartialReplies(t *testing.T) {
	for _, kind := range []string{"anthropic", "openai"} {
		for name, reply := range map[string]string{
			"no-usage": map[string]string{"anthropic": `{"type":"message","model":"","content":[]}`, "openai": `{"choices":[{"message":{"content":null}}]}`}[kind],
			"not-json": "<html>",
			"error":    `{"type":"error"}`,
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				s, _ := server(t, 200, reply)
				got, e := open(t, kind, s.URL).Send(context.Background(), request)
				if name != "no-usage" {
					if !errors.Is(e, ErrLost) {
						t.Fatal(e)
					}
					return
				}
				must(t, e)
				if got.Usage != nil || got.Model != "" || got.ToolCalls == nil {
					t.Fatalf("%+v", got)
				}
			})
		}
	}
	for in, want := range map[string]string{`{"a":1}`: `{"a":1}`, `{"a":1,"a":2}`: `"{\"a\":1,\"a\":2}"`, ``: `""`, `null`: `"null"`, `{`: `"{"`} {
		if got := string(arguments([]byte(in))); got != want {
			t.Fatal(in, got)
		}
	}
}

// A reply that stopped at a limit is not a whole answer.
func TestCutReplies(t *testing.T) {
	reply := map[string]string{
		"anthropic": `{"type":"message","model":"m","content":[{"type":"text","text":"half"}],"stop_reason":%s}`,
		"openai":    `{"model":"m","choices":[{"finish_reason":%s,"message":{"content":"half"}}]}`,
	}
	for kind, reasons := range map[string]map[string]bool{
		"anthropic": {`"end_turn"`: false, `"tool_use"`: false, `"stop_sequence"`: false, `null`: false, `"max_tokens"`: true, `"refusal"`: true, `"pause_turn"`: true, `"later"`: true},
		"openai":    {`"stop"`: false, `"tool_calls"`: false, `null`: false, `"length"`: true, `"content_filter"`: true, `"later"`: true},
	} {
		for reason, want := range reasons {
			s, _ := server(t, 200, fmt.Sprintf(reply[kind], reason))
			got, e := open(t, kind, s.URL).Send(context.Background(), request)
			must(t, e)
			if got.Cut != want || got.Text != "half" {
				t.Errorf("%s %s %+v", kind, reason, got)
			}
		}
	}
}

func TestFailures(t *testing.T) {
	for _, kind := range []string{"anthropic", "openai"} {
		t.Run(kind+"/status", func(t *testing.T) {
			s, _ := server(t, 429, "echo "+secret)
			_, e := open(t, kind, s.URL).Send(context.Background(), request)
			var refused *StatusError
			if !errors.As(e, &refused) || refused.Code != 429 || refused.RequestID != "req-1" || strings.Contains(e.Error(), secret) {
				t.Fatal(e)
			}
		})
		// A lost connection must not be tried again on a new one.
		t.Run(kind+"/disconnect", func(t *testing.T) {
			var n atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				n.Add(1)
				c, _, _ := w.(http.Hijacker).Hijack()
				c.Close()
			}))
			defer s.Close()
			_, e := open(t, kind, s.URL).Send(context.Background(), request)
			if e != ErrLost || n.Load() != 1 {
				t.Fatal(e, n.Load())
			}
		})
		t.Run(kind+"/redirect", func(t *testing.T) {
			other, seen := server(t, 200, "{}")
			s := httptest.NewServer(http.RedirectHandler(strings.Replace(other.URL, "127.0.0.1", "localhost", 1), http.StatusTemporaryRedirect))
			defer s.Close()
			p := open(t, kind, s.URL)
			_, e := p.Send(context.Background(), request)
			var refused *StatusError
			if !errors.As(e, &refused) || refused.Code != http.StatusTemporaryRedirect {
				t.Fatal(e)
			}
			pr, e := p.Probe(context.Background())
			must(t, e)
			if pr.Authenticated || len(*seen) != 0 {
				t.Fatal(pr, *seen)
			}
		})
		t.Run(kind+"/cancel", func(t *testing.T) {
			release := make(chan struct{})
			s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
			defer s.Close()
			defer close(release)
			ctx, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer stop()
			if _, e := open(t, kind, s.URL).Send(ctx, request); e != ErrLost {
				t.Fatal(e)
			}
		})
	}
}

func TestSettings(t *testing.T) {
	good := Settings{ID: "remote", Provider: "openai", Endpoint: "https://models.invalid/base", Model: policy.Model{Vendor: "v", Name: "n", Version: "1"}, MaxTokens: 1, Credential: Credential{Env: "ARIADNE_TEST_CREDENTIAL"}}
	must(t, good.check())
	for name, change := range map[string]func(*Settings){
		"plain-http":  func(s *Settings) { s.Endpoint = "http://models.invalid" },
		"private-ip":  func(s *Settings) { s.Endpoint = "http://192.0.2.1:80" },
		"user":        func(s *Settings) { s.Endpoint = "https://user:pass@models.invalid" },
		"query":       func(s *Settings) { s.Endpoint = "https://models.invalid?key=1" },
		"no-endpoint": func(s *Settings) { s.Endpoint = "" },
		"two-sources": func(s *Settings) { s.Credential.File = "/x" },
		"no-source":   func(s *Settings) { s.Credential = Credential{} },
		"no-version":  func(s *Settings) { s.Model.Version = "" },
		"script":      func(s *Settings) { s.Script = "/x" },
		"provider":    func(s *Settings) { s.Provider = "auto" },
		"id":          func(s *Settings) { s.ID = "../x" },
		"tokens":      func(s *Settings) { s.MaxTokens = 0 },
		"fake":        func(s *Settings) { s.Provider = "fake" },
	} {
		t.Run(name, func(t *testing.T) {
			s := good
			change(&s)
			if _, e := Open(s); !errors.Is(e, ErrSettings) {
				t.Fatal(e)
			}
		})
	}
	for _, url := range []string{"http://127.0.0.1:1", "http://localhost:1", "http://[::1]:1"} {
		if _, e := endpoint(url); e != nil {
			t.Fatal(url, e)
		}
	}
	// Other variables never stand in for the one that the settings name.
	t.Setenv("ARIADNE_TEST_CREDENTIAL", "")
	t.Setenv("ARIADNE_TEST_OTHER", secret)
	if _, e := Open(good); !errors.Is(e, ErrSettings) {
		t.Fatal(e)
	}
	t.Setenv("ARIADNE_TEST_CREDENTIAL", secret)
	_, e := Open(good)
	must(t, e)

	file := t.TempDir() + "/channel.json"
	for text, ok := range map[string]bool{
		`{"id":"f","provider":"fake","model":{"vendor":"v","name":"n","version":"1"},"script":"/s.json"}`:             true,
		`{"id":"f","provider":"fake","model":{"vendor":"v","name":"n","version":"1"},"script":"s.json"}`:              false,
		`{"id":"f","provider":"fake","model":{"vendor":"v","name":"n","version":"1"},"script":"/s.json","api_key":1}`: false,
	} {
		must(t, os.WriteFile(file, []byte(text), 0600))
		if _, e := Load(file); (e == nil) != ok {
			t.Fatal(text, e)
		}
	}
}

func TestFake(t *testing.T) {
	tools := []Tool{}
	for _, name := range []string{"note", "contrast", "request_run", "preview", "propose", "describe_unit", "describe_run"} {
		tools = append(tools, Tool{Name: name})
	}
	script, e := filepath.Abs("../../examples/p04-agents/model")
	must(t, e)
	provider := func(name string) Provider {
		p, e := Open(Settings{ID: "f", Provider: "fake", Model: policy.Model{Vendor: "synthetic", Name: "fake", Version: "1"}, Script: script + "/" + name})
		must(t, e)
		return p
	}
	send := func(name string, turn int, text string, tools []Tool) (Response, error) {
		return provider(name).Send(context.Background(), Request{Messages: []string{text}, Tools: tools, Turn: turn})
	}
	r, e := send("normal.json", 1, "text", tools)
	must(t, e)
	if r.RequestID != "synthetic-normal-2" || *r.Usage != 124 || r.Model != "fake" || r.ToolCalls[0].Name != "describe_unit" {
		t.Fatalf("%+v", r)
	}
	if r, e = send("usage_unknown.json", 0, "用量", tools); e != nil || r.Usage != nil {
		t.Fatal(r, e)
	}
	if _, e = send("lost_reply.json", 1, "text", tools); e != ErrLost {
		t.Fatal(e)
	}
	for _, c := range []struct {
		turn  int
		text  string
		tools []Tool
	}{{1, "other", tools}, {1, "text", tools[1:]}, {8, "text", tools}} {
		if _, e = send("normal.json", c.turn, c.text, c.tools); !errors.Is(e, ErrScript) {
			t.Fatal(e)
		}
	}
	pr, e := provider("normal.json").Probe(context.Background())
	if must(t, e); !pr.Handshake {
		t.Fatal(pr)
	}
	if _, e = provider("absent.json").Probe(context.Background()); !errors.Is(e, ErrScript) {
		t.Fatal(e)
	}
}
