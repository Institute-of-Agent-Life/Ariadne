// Package yukitest serves synthetic Yuki exchanges on the loopback interface.
package yukitest

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type Exchange struct {
	Method     string          `json:"method"`
	Path       string          `json:"path"`
	Origin     string          `json:"origin"`
	Request    json.RawMessage `json:"request"`
	Status     int             `json:"status"`
	Response   json.RawMessage `json:"response"`
	DelayMS    int             `json:"delay_ms"`
	Disconnect bool            `json:"disconnect_after_send"`
}
type Script struct {
	Synthetic       bool       `json:"synthetic"`
	Origin          string     `json:"origin"`
	Entry           string     `json:"entry"`
	PayloadHash     string     `json:"payload_hash"`
	CancelRequested bool       `json:"cancel_requested"`
	Exchanges       []Exchange `json:"exchanges"`
}
type Target struct {
	Device  string `json:"device_id"`
	Client  string `json:"instance_id"`
	Version string `json:"input_version"`
}
type Submission struct {
	RequestID   string `json:"request_id"`
	Text        string `json:"text"`
	Attachments []any  `json:"attachments"`
	AgentTarget Target `json:"agent_target"`
}

// Load reads one script. Each pair in swap replaces a value everywhere, which
// binds a script to the ids and the text of a real job.
func Load(t testing.TB, dir, name string, swap ...string) *Script {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(dir, name+".json"))
	if e != nil {
		t.Fatal(e)
	}
	for i := range swap {
		b, _ := json.Marshal(swap[i])
		swap[i] = string(b[1 : len(b)-1])
	}
	raw = []byte(strings.NewReplacer(swap...).Replace(string(raw)))
	var s Script
	if e = json.Unmarshal(raw, &s); e != nil || !s.Synthetic || len(s.Exchanges) < 2 {
		t.Fatal(name, e)
	}
	return &s
}

// Submitted returns the original submission of a script.
func (s *Script) Submitted(t testing.TB) (operation, target string, body Submission) {
	t.Helper()
	x := s.Exchanges[1]
	if e := json.Unmarshal(x.Request, &body); e != nil || x.Method != "POST" {
		t.Fatal(e)
	}
	if rest, ok := strings.CutPrefix(x.Path, "/client/v1/works/"); ok {
		return "work_input", strings.TrimSuffix(rest, "/inputs"), body
	}
	return "message", "", body
}

// Hash is written apart from the client, so that both must agree.
func Hash(operation, target, text string, attachments []any) string {
	var to any
	if target != "" {
		to = target
	}
	if attachments == nil {
		attachments = []any{}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if e := enc.Encode([]any{operation, to, map[string]any{"text": text, "attachments": attachments}}); e != nil {
		panic(e)
	}
	var ascii strings.Builder
	for _, r := range strings.TrimSuffix(out.String(), "\n") {
		switch {
		case r > 0xffff:
			r -= 0x10000
			fmt.Fprintf(&ascii, `\u%04x\u%04x`, 0xd800+r>>10, 0xdc00+r&0x3ff)
		case r > 0x7e:
			fmt.Fprintf(&ascii, `\u%04x`, r)
		default:
			ascii.WriteRune(r)
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(ascii.String())))
}

// Server records every request before it answers.
type Server struct {
	URL          string
	t            testing.TB
	token, entry string
	http         *httptest.Server

	mu     sync.Mutex
	counts map[string]int
	bodies []string
}

func listen(t testing.TB, token, entry string, answer http.HandlerFunc) *Server {
	t.Helper()
	s := &Server{t: t, token: token, entry: entry, counts: map[string]int{}}
	s.http = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, e := io.ReadAll(r.Body)
		if e != nil {
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		s.mu.Lock()
		s.counts[r.Method+" "+r.URL.Path]++
		s.bodies = append(s.bodies, r.URL.String()+"\n"+string(body))
		s.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Yuki-Entry") != entry {
			t.Errorf("request without its credentials: %s %s", r.Method, r.URL.Path)
			Reply(w, 401, map[string]any{"error": "unauthorized"})
			return
		}
		answer(w, r)
	}))
	s.URL = s.http.URL
	t.Cleanup(func() {
		s.http.Close()
		if resp, e := http.Get(s.URL); e == nil {
			resp.Body.Close()
			t.Error("the listener outlived its test")
		}
	})
	return s
}
func Reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// Count adds up the requests whose method matches and whose path starts with
// prefix. An empty method matches all.
func (s *Server) Count(method, prefix string) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.counts {
		m, path, _ := strings.Cut(k, " ")
		if (method == "" || m == method) && strings.HasPrefix(path, prefix) {
			n += v
		}
	}
	return n
}

// Cancels returns the number of cancel commands per Work.
func (s *Server) Cancels() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for k, n := range s.counts {
		if rest, ok := strings.CutPrefix(k, "POST /client/v1/works/"); ok && strings.HasSuffix(rest, "/cancel") {
			out[strings.TrimSuffix(rest, "/cancel")] = n
		}
	}
	return out
}

// Bodies returns the target and the body of every request.
func (s *Server) Bodies() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bodies...)
}

// Player serves a script in its order, with one listener per origin.
type Player struct {
	Origins map[string]*Server
	mu      sync.Mutex
	script  *Script
	next    int
}

func Play(t testing.TB, s *Script, token string) *Player {
	t.Helper()
	p := &Player{Origins: map[string]*Server{}, script: s}
	for _, x := range append([]Exchange{{Origin: s.Origin}}, s.Exchanges...) {
		origin := x.Origin
		if origin == "" || p.Origins[origin] != nil {
			continue
		}
		p.Origins[origin] = listen(t, token, s.Entry, func(w http.ResponseWriter, r *http.Request) { p.answer(t, origin, w, r) })
	}
	return p
}

// Main is the origin that the script starts with.
func (p *Player) Main() *Server { return p.Origins[p.script.Origin] }

// Left is the number of exchanges that nothing has asked for yet.
func (p *Player) Left() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.script.Exchanges) - p.next
}
func (p *Player) answer(t testing.TB, origin string, w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.next < len(p.script.Exchanges) {
		x := p.script.Exchanges[p.next]
		at := x.Origin
		if at == "" {
			at = p.script.Origin
		}
		var want, got any
		json.Unmarshal(x.Request, &want)
		json.Unmarshal(body, &got)
		if x.Method == r.Method && x.Path == r.URL.RequestURI() && at == origin && reflect.DeepEqual(want, got) {
			p.next++
			time.Sleep(time.Duration(x.DelayMS) * time.Millisecond)
			if x.Disconnect {
				Drop(w)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(x.Status)
			w.Write(x.Response)
			return
		}
	}
	// The client confirms its identity before every reading of a request.
	for _, x := range p.script.Exchanges[:p.next] {
		if at := cmp.Or(x.Origin, p.script.Origin); at == origin && r.Method == "GET" && r.URL.Path == "/client/v1/me" && x.Method == r.Method && x.Path == r.URL.RequestURI() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(x.Status)
			w.Write(x.Response)
			return
		}
	}
	t.Errorf("unlisted request at %d: %s %s %s", p.next, r.Method, r.URL.RequestURI(), body)
	Reply(w, 404, map[string]any{"error": "not_found"})
}

// Drop closes the connection without an answer.
func Drop(w http.ResponseWriter) {
	conn, _, e := w.(http.Hijacker).Hijack()
	if e == nil {
		conn.Close()
	}
}
