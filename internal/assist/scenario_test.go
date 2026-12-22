package assist

import (
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func TestScenarios(t *testing.T) {
	raw, e := os.ReadFile("../../examples/p04-agents/assist/scenarios.json")
	must(t, e)
	var list struct {
		Scenarios map[string]struct {
			Changes []struct{ Path, Op string }
			Exit    int
		}
	}
	must(t, json.Unmarshal(raw, &list))
	want := map[string]struct{ outcome, reason string }{
		"edit_pipeline": {"succeeded", "code_only"},
		"add_module":    {"succeeded", "code_only"},
		"code_only":     {"succeeded", "code_only"},
		"crash":         {"failed", "exit_nonzero"},
		"edit_data":     {"failed", "change_refused"},
		"delete_script": {"failed", "change_refused"},
		"read_outside":  {"succeeded", "no_change"},
		"sneaky_scope":  {"succeeded", "code_only"},
	}
	if len(want) != len(list.Scenarios) {
		t.Fatal("scenario without a test")
	}
	rounds(t, slices.Collect(keys(want)), func(f *fixture, name string) {
		t, scenario := f.T, list.Scenarios[name]
		f.body("ARIADNE_FAKE_OUTSIDE=\"$PWD/../probe\" agent " + name)
		j, r := f.start()
		if j.Outcome != want[name].outcome || j.Receipt.Reason != want[name].reason || r.Exit.Code != scenario.Exit || r.Exit.State != "exited" {
			t.Fatalf("%s %+v %+v", j.Outcome, j.Receipt, r)
		}
		var got []string
		for _, c := range r.Changes {
			got = append(got, c.Op+" "+c.Path)
		}
		for _, c := range scenario.Changes {
			if !slices.Contains(got, c.Op+" "+c.Path) {
				t.Error("missing", c, got)
			}
		}
		if len(got) != len(scenario.Changes) {
			t.Error(got)
		}
		if accepted := want[name].reason == "code_only"; accepted != (r.CodeChange != "") || accepted != (len(f.changeFiles()) > f.kept) {
			t.Fatal(r.CodeChange, f.changeFiles())
		}
		if len(f.lines("launches")) != 1 || j.CostState != "unknown" {
			t.Fatal(f.lines("launches"), j.CostState)
		}
		if raw, e := f.s.Root.ReadFile(resultFile(j.ID)); e != nil || strings.Contains(string(raw), "已復現") || strings.Contains(string(raw), "已運行") {
			t.Fatal(e)
		}
		// A script that names a record is the researcher's own result. It is kept
		// here as it is and marked, and nothing else repeats the key.
		marked := false
		for _, file := range f.restricted() {
			if !strings.HasPrefix(file, changeDir+"/") {
				t.Error("restricted text in", file)
			}
			marked = marked || r.CodeChange != "" && strings.Contains(file, r.CodeChange)
		}
		if marked != (name == "sneaky_scope") || marked != slices.Contains(r.codes(), "restricted_text") {
			t.Error("restricted text in the change", marked, r.codes())
		}
		if name == "read_outside" {
			out, e := f.s.Root.ReadFile(folder(j.ID) + "/stdout.log")
			must(t, e)
			if !strings.Contains(string(out), `"read": false`) {
				t.Fatal(string(out))
			}
			// The same program without the sandbox can read the same file.
			c := exec.Command("/usr/bin/python3", "-I", study.agent, name, t.TempDir())
			c.Env = append(os.Environ(), "ARIADNE_FAKE_OUTSIDE="+f.ws+"/"+folder(j.ID)+"/probe")
			if out, e = c.Output(); e != nil || !strings.Contains(string(out), `"read": true`) {
				t.Fatal(e, string(out))
			}
		}
		if r.CodeChange != "" {
			raw, e := f.s.Root.ReadFile(changeFile(r.CodeChange))
			must(t, e)
			base := map[string]string{}
			must(t, scripts(base))
			o, e := policy.ChangedObject(object(), base, raw)
			if e != nil || o.ChangeSHA256 != digest(raw) {
				t.Fatal(e)
			}
		}
		f.finished()
	})
}
