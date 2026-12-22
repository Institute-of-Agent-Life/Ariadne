package assist

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func keys[V any](m map[string]V) iter.Seq[string] { return maps.Keys(m) }
func encode(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
func decode(s string, v any) error { return json.Unmarshal([]byte(s), v) }

func TestArguments(t *testing.T) {
	for name, want := range map[string]string{
		"codex":  "exec --json --color never --ephemeral --skip-git-repo-check --ignore-user-config --ignore-rules --dangerously-bypass-approvals-and-sandbox --model m-1 -",
		"claude": "--print --input-format text --output-format json --no-session-persistence --no-chrome --disable-slash-commands --dangerously-skip-permissions --model m-1",
		"agy":    "--no-server --disable-slash-commands --dangerously-skip-permissions --input-format text --output-format json --model m-1 --print",
		"fake":   "--model m-1",
	} {
		if got, e := arguments(name, "m-1"); e != nil || strings.Join(got, " ") != want {
			t.Error(name, got, e)
		}
		for _, model := range []string{"", "unknown", "-c", "a b", "a\nb"} {
			if _, e := arguments(name, model); !errors.Is(e, ErrSetting) {
				t.Errorf("%s %q %v", name, model, e)
			}
		}
	}
	if _, e := arguments("other", "m"); !errors.Is(e, ErrSetting) {
		t.Error(e)
	}
}

const codexLog = `{"type":"thread.started","thread_id":"thread-1"}
not json
{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":3}}
{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":2}}
`
const claudeLog = `{"type":"result","session_id":"session-1","total_cost_usd":0.25,"usage":{"input_tokens":7,"output_tokens":9},"modelUsage":{"synthetic":{}}}`

func TestReportedUsage(t *testing.T) {
	five := int64(5)
	for _, c := range []struct {
		adapter, out string
		want         Usage
	}{
		{"codex", codexLog, Usage{Source: "thread-1", Input: 15, Output: 5}},
		{"codex", `{"type":"thread.started","thread_id":"thread-1"}`, Usage{}},
		{"claude", claudeLog, Usage{Source: "session-1", Model: "synthetic", Input: 7, Output: 9, Dollars: "0.25"}},
		{"claude", `{"session_id":"session-1"}`, Usage{}},
		{"claude", "text", Usage{}},
		{"agy", claudeLog, Usage{}},
		{"fake", "text\n" + `{"usage_id":"u","model":"m","amount":5}`, Usage{Source: "u", Model: "m", Amount: &five}},
		{"fake", "", Usage{}},
	} {
		if got := adapters[c.adapter].parse([]byte(c.out)); encode(got) != encode(c.want) {
			t.Errorf("%s: %+v", c.adapter, got)
		}
	}
}

// Stand-ins receive the real arguments through the sandbox, without a shell.
func TestStandIns(t *testing.T) {
	logs := map[string]string{"codex": codexLog, "claude": claudeLog, "agy": claudeLog}
	rounds(t, slices.Collect(keys(logs)), func(f *fixture, name string) {
		t := f.T
		f.body(`printf '%s\n' "$@" >"$T/args"; cat >"$T/input"; cat "$T/reply"; agent edit_pipeline >/dev/null`)
		must(t, os.WriteFile(f.tools+"/reply", []byte(logs[name]), 0600))
		f.r.Channel.Adapter = name
		f.r.Price = func(u Usage) (int64, bool) { return u.Input + u.Output, u.Input > 0 }
		j, r := f.start()
		want, e := arguments(name, "synthetic")
		must(t, e)
		if got := f.lines("args"); !slices.Equal(got, want) || r.CodeChange == "" {
			t.Fatal(got, r)
		}
		if got := f.lines("input"); !slices.Equal(got, []string{"請修改腳本"}) {
			t.Fatal(got)
		}
		settled := map[string]int64{"codex": 20, "claude": 16}[name]
		if j.Cost != settled || (j.CostState == "settled") != (name != "agy") {
			t.Fatal(j.CostState, j.Cost, j.Usage)
		}
	})
}

func TestSettlement(t *testing.T) {
	cases := map[string]struct {
		out   string
		state string
		cost  int64
	}{
		"amount":          {`{"usage_id":"u-1","model":"synthetic","amount":3}`, "settled", 3},
		"nothing":         {`done`, "unknown", 0},
		"another model":   {`{"usage_id":"u-1","model":"other","amount":3}`, "unknown", 0},
		"no source":       {`{"model":"synthetic","amount":3}`, "unknown", 0},
		"negative":        {`{"usage_id":"u-1","amount":-3}`, "unknown", 0},
		"credential":      {`{"usage_id":"` + secretValue + `","amount":3}`, "unknown", 0},
		"failed but paid": {`{"usage_id":"u-1","amount":3}'; exit 4; echo '`, "settled", 3},
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		c := cases[name]
		f.body("echo '" + c.out + "'")
		j, _ := f.start()
		if j.CostState != c.state || j.Cost != c.cost || (name == "failed but paid") != (j.Outcome == "failed") {
			f.Fatal(j.CostState, j.Cost, j.Outcome)
		}
		again, e := f.r.Start(f.binding)
		must(f.T, e)
		if again.Cost != c.cost || len(f.lines("launches")) == 0 {
			f.Fatal(again.Cost)
		}
		f.noSecret()
	})
}

// A cut stream lost the later part of the usage. Its first part is not a bill.
func TestCutUsage(t *testing.T) {
	first, rest, ok := strings.Cut(codexLog, "\n{\"type\":\"turn.completed\"")
	if !ok {
		t.Fatal("fixture")
	}
	long := `{"type":"item.completed","text":"` + strings.Repeat("x", maxOutput) + "\"}\n"
	cases := map[string]string{
		"between two": first + "\n{\"type\":\"turn.completed\"" + strings.Replace(rest, "\n{\"type\":\"turn.completed\"", "\n"+long+"{\"type\":\"turn.completed\"", 1),
		"after all":   codexLog + "\n" + long,
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		must(f.T, os.WriteFile(f.tools+"/reply", []byte(cases[name]), 0600))
		f.body(`cat "$T/reply"; agent edit_pipeline >/dev/null`)
		f.r.Channel.Adapter = "codex"
		f.r.Price = func(u Usage) (int64, bool) { return u.Input + u.Output, u.Input > 0 }
		j, r := f.start()
		if j.CostState != "unknown" || j.Cost != 0 || !slices.Contains(r.codes(), "usage_incomplete") || r.CodeChange == "" {
			f.Fatal(j.CostState, j.Cost, r.codes())
		}
	})
}

// The record names the model that answered, not the one that was asked for.
func TestAuthor(t *testing.T) {
	cases := map[string]struct{ out, reported, model, reason string }{
		"same":     {`{"usage_id":"u","model":"synthetic","amount":1}`, "synthetic", "synthetic", ""},
		"other":    {`{"usage_id":"u","model":"other","amount":1}`, "other", "unknown", "model_differs"},
		"none":     {`done`, "unknown", "unknown", "model_not_reported"},
		"withheld": {`{"usage_id":"u","model":"c00002","amount":1}`, "unknown", "unknown", "model_withheld"},
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		c := cases[name]
		f.body("agent edit_pipeline >/dev/null; echo '" + c.out + "'")
		j, r := f.start()
		a := r.Author
		if a == nil || a.Requested.Name != "synthetic" || a.Reported.Name != c.reported || a.Executor.Model.Name != c.model || a.Fingerprint != a.Executor.Fingerprint() {
			f.Fatalf("%+v", a)
		}
		if (a.Fingerprint == j.Executor) != (name == "same") || j.Executor != f.fp || c.reason != "" && !slices.Contains(r.codes(), c.reason) || r.CodeChange == "" {
			f.Fatal(a.Fingerprint, r.codes())
		}
	})
}

// An identity that does not name the model shows no link between the model of
// the call and the one that was allowed.
func TestUnknownModel(t *testing.T) {
	cases := map[string]policy.Model{
		"not reported": {Vendor: "unknown", Name: "unknown", Version: "unknown"},
		"another":      {Vendor: "synthetic", Name: "other", Version: "1"},
		"changed":      {Vendor: "synthetic", Name: "synthetic", Version: "1"},
	}
	for name, actual := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := setup(t, "agent edit_pipeline")
			if name == "changed" {
				f.r.Channel.Model = "another"
			} else {
				asked := policy.Model{Vendor: "synthetic", Name: "synthetic", Version: "1"}
				who, e := f.r.Identify(policy.Tool{Name: "fake", Version: "1", Path: f.tools + "/tool"}, asked, actual)
				must(t, e)
				if who.Requested != asked || who.Reported != actual || who.Executor.Model.Name != "unknown" {
					t.Fatalf("%+v", who)
				}
				must(t, policy.ConfirmExecutor(f.s, who.Executor, true))
				f.fp = who.Fingerprint
				f.publish(true)
				f.access.Recipient, f.access.PolicyVersion = f.fp, 2
				f.binding = f.stage("other-identity")
				f.binding.PolicyVersion = 2
			}
			j, e := f.r.Start(f.binding)
			if !errors.Is(e, ErrSetting) || len(f.lines("launches")) != 0 || len(f.changeFiles()) != 0 {
				t.Fatal(e, j, f.lines("launches"))
			}
			if j = f.job(); j.Exec != "abandoned" || j.CostState != "settled" || j.Cost != 0 || !slices.Contains(f.result().codes(), "invalid_setting") {
				t.Fatal(j.Exec, j.CostState, f.result().codes())
			}
		})
	}
}

func TestLongOutput(t *testing.T) {
	t.Parallel()
	f := setup(t, `echo first; /usr/bin/head -c 3000000 /dev/zero | /usr/bin/tr '\0' x; agent edit_pipeline`)
	j, r := f.start()
	raw, e := f.s.Root.ReadFile(folder(j.ID) + "/stdout.log")
	if e != nil || string(raw) != "first\n" || !slices.Contains(r.codes(), "log_truncated") || j.Outcome != "succeeded" {
		t.Fatal(e, len(raw), r)
	}
}

func TestProbe(t *testing.T) {
	t.Setenv("ARIADNE_UNLISTED", "x")
	tool := t.TempDir() + "/tool"
	write := func(body string) {
		must(t, os.WriteFile(tool, []byte("#!/bin/sh\n[ -z \"$ARIADNE_UNLISTED\" ] || exit 9\n"+body+"\n"), 0700))
	}
	c := Channel{Adapter: "codex", Model: "m", Credential: secretName}
	present := func(list []Evidence) string {
		var s string
		for _, x := range list {
			if x.At.IsZero() || !x.Present && x.Reason == "" || x.Present && (x.SHA256 == "" || len(x.Command) == 0) {
				t.Errorf("%+v", x)
			}
			if x.Present {
				s += x.Step + " "
			}
		}
		if len(list) != 3 || strings.Contains(encode(list), secretValue) || strings.Contains(encode(list), "someone") {
			t.Errorf("%+v", list)
		}
		return strings.TrimSpace(s)
	}
	for _, x := range []struct{ adapter, body, want string }{
		{"codex", `case "$*" in --version) echo "tool 1.2";; "login status") echo someone;; *) exit 5;; esac`, "found handshake authenticated"},
		{"claude", `case "$*" in --version) echo "$` + secretName + `";; "auth status") exit 1;; esac`, "found handshake"},
		{"agy", `case "$*" in --version) echo 1;; *) echo unexpected;; esac`, "found handshake"},
		{"codex", `exit 1`, "found"},
	} {
		write(x.body)
		c.Adapter = x.adapter
		list := c.Probe(context.Background(), tool)
		if got := present(list); got != x.want {
			t.Errorf("%s: %s", x.adapter, got)
		}
		if x.want == "found handshake authenticated" && list[2].Version != "tool 1.2" {
			t.Error(list[2])
		}
	}
	if got := present(c.Probe(context.Background(), tool+"-missing")); got != "" {
		t.Error(got)
	}
	c.Credential = "ARIADNE_TEST_UNSET"
	if got := present(c.Probe(context.Background(), tool)); got != "" {
		t.Error(got)
	}
}
