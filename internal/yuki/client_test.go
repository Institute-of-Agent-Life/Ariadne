package yuki

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki/yukitest"
)

func TestOpen(t *testing.T) {
	good := channelTo("https://Yuki.Invalid:443/")
	c, e := Open(good)
	must(t, e)
	if c.Origin() != "https://yuki.invalid" {
		t.Fatal(c.Origin())
	}
	for _, origin := range []string{"http://yuki.invalid", "http://localhost:80", "http://10.0.0.1", "ftp://127.0.0.1", "https://u:p@yuki.invalid", "https://yuki.invalid/path", "https://yuki.invalid?x=1", "https://yuki.invalid#x", "yuki.invalid", ""} {
		x := good
		x.Origin = origin
		if _, e := Open(x); !errors.Is(e, ErrChannel) {
			t.Error("accepted", origin, e)
		}
	}
	for _, origin := range []string{"http://127.0.0.1:80", "http://[::1]:9"} {
		x := good
		x.Origin = origin
		_, e := Open(x)
		must(t, e)
	}
	file := t.TempDir() + "/token"
	must(t, os.WriteFile(file, []byte(synthetic+"\n"), 0600))
	t.Setenv("YUKI_TEST_SPLIT", synthetic+"\nX-Other: 1")
	for name, edit := range map[string]func(*Channel){
		"both sources": func(c *Channel) { c.TokenFile = file },
		"no source":    func(c *Channel) { c.TokenEnv = "" },
		"unset":        func(c *Channel) { c.TokenEnv = "YUKI_TEST_UNSET" },
		"header split": func(c *Channel) { c.TokenEnv = "YUKI_TEST_SPLIT" },
		"missing file": func(c *Channel) { c.TokenEnv, c.TokenFile = "", file+"-absent" },
		"entry":        func(c *Channel) { c.Entry = "a\r\nb" },
		"device":       func(c *Channel) { c.DeviceID = "" },
	} {
		x := good
		edit(&x)
		if _, e := Open(x); !errors.Is(e, ErrChannel) || strings.Contains(e.Error(), synthetic) {
			t.Error(name, e)
		}
	}
	good.TokenEnv, good.TokenFile = "", file
	if c, e = Open(good); e != nil || c.token != synthetic {
		t.Fatal(e)
	}
}

// Each step of access has its own evidence, and a failure keeps the earlier ones.
func TestConnect(t *testing.T) {
	t.Parallel()
	svc := yukitest.Serve(t, synthetic, "synthetic-entry")
	var answer func(w http.ResponseWriter)
	svc.Handle = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		// Once the reply is out, the test may set the next answer.
		reply := answer
		if reply != nil {
			reply(w)
		}
		return reply != nil
	}
	me := func(edit func(map[string]any)) func(http.ResponseWriter) {
		v := map[string]any{"person_id": "p", "request_person_id": "r", "binding_id": "synthetic-entry", "conversation_id": "c"}
		edit(v)
		return func(w http.ResponseWriter) { yukitest.Reply(w, 200, v) }
	}
	for _, x := range []struct {
		name, steps string
		answer      func(http.ResponseWriter)
		fails       error
	}{
		{"complete", "found handshake authenticated", nil, nil},
		{"unauthorized", "found handshake", func(w http.ResponseWriter) {
			yukitest.Reply(w, 401, map[string]any{"error": "unauthorized", "echo": synthetic})
		}, &Refusal{401, "unauthorized"}},
		{"another service", "found", func(w http.ResponseWriter) { w.Write([]byte("<html>" + synthetic)) }, jobs.ErrUnverified},
		{"other entry", "found handshake", me(func(v map[string]any) { v["binding_id"] = "other" }), jobs.ErrUnverified},
		{"missing field", "found", me(func(v map[string]any) { delete(v, "request_person_id") }), jobs.ErrUnverified},
		{"wrong type", "found", me(func(v map[string]any) { v["person_id"] = 7 }), jobs.ErrUnverified},
		{"echoed token", "found", me(func(v map[string]any) { v["person_id"] = synthetic }), jobs.ErrUnverified},
		{"too long", "found", me(func(v map[string]any) { v["filler"] = strings.Repeat("x", 5<<20) }), jobs.ErrUnverified},
		{"dropped", "", yukitest.Drop, ErrOffline},
	} {
		answer = x.answer
		c, e := Open(channelTo(svc.URL))
		must(t, e)
		got, e := c.Connect(t.Context())
		var steps []string
		for _, v := range got.Evidence {
			steps = append(steps, v.Step)
			if v.Origin != svc.URL || v.Request == "" || len(v.SHA256) != 64 || time.Since(v.At) > time.Minute {
				t.Error(x.name, v)
			}
		}
		var r, want *Refusal
		same := errors.Is(e, x.fails) || errors.As(x.fails, &want) && errors.As(e, &r) && *r == *want
		if strings.Join(steps, " ") != x.steps || !same || e != nil && strings.Contains(e.Error(), synthetic) {
			t.Error(x.name, steps, e)
		}
	}
}

// The second service must not see the token, whichever request is redirected.
func TestRedirect(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"GET", "POST"} {
		for _, code := range []int{302, 307, 308} {
			elsewhere := yukitest.Serve(t, synthetic, "synthetic-entry")
			l, svc := serving(t, "summary")
			svc.Handle = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
				if r.Method != method || r.URL.Path == "/client/v1/me" {
					return false
				}
				w.Header().Set("Location", elsewhere.URL+r.URL.Path)
				w.WriteHeader(code)
				return true
			}
			clock := time.Now()
			l.now = func() time.Time { return clock }
			l.Pause = func(_ context.Context, d time.Duration) error { clock = clock.Add(d); return nil }
			j, e := l.Delegate(t.Context(), l.request)
			must(t, e)
			if n := elsewhere.Count("", "/"); n != 0 {
				t.Error("followed a redirect", method, code, n)
			}
			// An unreadable request stays open. A submission that the service
			// never recorded did not happen.
			if want := map[string]string{"GET": "unverified", "POST": "abandoned"}[method]; j.Exec != want || svc.Count("POST", "/") != 1 {
				t.Error(method, code, j.Exec, svc.Count("POST", "/"))
			}
			l.sound()
		}
	}
}

// A service may add fields. It may not leave one out or change its type.
func TestRequiredFields(t *testing.T) {
	t.Parallel()
	type edit struct {
		name   string
		change func(map[string]any)
		reason string
	}
	cases := []edit{{"unknown field", func(m map[string]any) { m["added"] = []int{1} }, ""}}
	for _, name := range []string{"operation", "target", "agent_target", "payload_hash", "turn", "works", "input_disposition", "adopted_work"} {
		cases = append(cases,
			edit{"without " + name, func(m map[string]any) { delete(m, name) }, "response_invalid"},
			edit{"mistyped " + name, func(m map[string]any) { m[name] = 7 }, map[string]string{"agent_target": "agent_target_mismatch"}[name]})
	}
	for _, name := range []string{"work_id", "state", "revision", "reason", "active"} {
		cases = append(cases, edit{"work without " + name, func(m map[string]any) {
			w := yukitest.Root("w1", "running", 1, true)
			delete(w, name)
			m["works"] = []any{w}
		}, "response_invalid"})
	}
	cases = append(cases,
		edit{"open end", func(m map[string]any) { m["turn"] = map[string]any{"state": "ended", "outcome": nil} }, "response_invalid"},
		edit{"unknown turn", func(m map[string]any) { m["turn"] = map[string]any{"state": "paused", "outcome": nil} }, "response_invalid"},
		edit{"unknown disposition", func(m map[string]any) { m["input_disposition"] = "later" }, "response_invalid"},
		edit{"split revision", func(m map[string]any) {
			m["works"] = []any{yukitest.Root("w1", "running", 1, true), yukitest.Root("w1", "running", 2, true)}
		}, "response_invalid"},
		edit{"echoed token", func(m map[string]any) { m["operation"] = synthetic }, "response_invalid"},
		edit{"too long", func(m map[string]any) { m["filler"] = strings.Repeat("x", 5<<20) }, "response_invalid"},
		edit{"fractional revision", func(m map[string]any) {
			w := yukitest.Root("w1", "running", 1, true)
			w["revision"] = 1.5
			m["works"] = []any{w}
		}, "response_invalid"},
	)
	for part := range 4 {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			l, svc := serving(t, "summary")
			for i, x := range cases {
				if i%4 != part {
					continue
				}
				l.request.ID, l.request.StepKey, l.request.OriginStep = fmt.Sprint("case-", i), x.name, x.name
				svc.Edit = x.change
				j, e := l.Delegate(t.Context(), l.request)
				must(t, e)
				want := x.reason
				if want == "" && x.name != "unknown field" {
					want = "response_invalid"
				}
				if x.name == "unknown field" && j.Exec != "exited" || want != "" && (j.Exec != "unverified" || l.reasons() != want) {
					t.Error(x.name, j.Exec, l.reasons())
				}
			}
			l.sound()
		})
	}
}
