package record

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var errCut = errors.New("cut")

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func root(t *testing.T) *os.Root {
	r, e := os.OpenRoot(t.TempDir())
	must(t, e)
	t.Cleanup(func() { r.Close() })
	return r
}

var zeros = strings.Repeat("0", 64)

func pinned(kind, id string) Ref { return Ref{Kind: kind, ID: id, SHA256: zeros} }

// filled completes a decision of the entry "decision" the way a caller does.
func filled(d Decision) *Intent {
	d.Entry, d.Study, d.At, d.ProposedBy, d.DecidedBy, d.Reason = EntryDecision, Study{ID: "t01", Synthetic: true}, "2025-01-01T00:00:00Z", "proposer", "tester", "合成 <一>"
	d.Seen, d.PreviewSHA256, d.Evidence = &Seen{Objects: []Viewed{}}, new(zeros), []Ref{}
	return NewIntent(d)
}

// ready adds the files and the index.
func ready(in *Intent, files ...File) *Intent {
	planned := []string{}
	for _, f := range files {
		in.Add(f.Path, f.Data)
		planned = append(planned, f.Path)
	}
	in.Index = &File{Path: IndexFile("decision", in.RequestID), Data: encode(map[string]any{"request_id": in.RequestID, "id": in.Decision.ID, "content_sha256": zeros, "complete": true, "planned": planned, "result_sha256": fs.Hash(encode(in.Decision))})}
	return in
}

// record writes a decision after its request got an index, as a caller does.
func (in *Intent) record(r *os.Root, stage func(string) error) error {
	promised := bytes.Replace(in.Index.Data, []byte(`"complete":true`), []byte(`"complete":false`), 1)
	if e := errors.Join(r.MkdirAll(path.Dir(in.Index.Path), 0700), r.WriteFile(in.Index.Path, promised, 0600)); e != nil {
		return e
	}
	return Commit(r, in, stage)
}

func rejection(request string) *Intent { return rejectionOf(request, "p") }
func rejectionOf(request, id string) *Intent {
	return ready(filled(Decision{RequestID: request, Kind: Reject, Hold: &Hold{Target: pinned("proposal", "p"), ClaimSHA256: zeros, Impact: Impact{"proposal", id}}}))
}

// doubt rejects a version of a hypothesis.
func doubt(request string) *Intent {
	at := Thought(Study{ID: "t01", Synthetic: true}, "hypothesis", "h", 1, zeros)
	claim, _ := at.Claim()
	return ready(filled(Decision{RequestID: request, Kind: Reject, Hold: &Hold{Target: at, ClaimSHA256: claim, Impact: Impact{"hypothesis", "h"}}}))
}

// choice writes the first two mainlines of the study.
func choice(request string) *Intent {
	files := []File{{"mainline/t01@synthetic/v1.json", []byte(`{"text":"\u003c一\u003e","decision_request_id":"` + request + `"}`)}, {"mainline/t01@synthetic/v2.json", []byte(`{"n":"` + request + `"}`)}}
	d := Decision{RequestID: request, Kind: Mainline, Mainline: &Choice{Run: "r", Scope: "all"}}
	for i, f := range files {
		d.Outputs = append(d.Outputs, Ref{Kind: "mainline", File: f.Path, Version: i + 1, SHA256: fs.Hash(f.Data)})
	}
	return ready(filled(d), files...)
}

func adoption(request string) *Intent {
	f := File{"adoptions/a.json", []byte(`{"decision_request_id":"` + request + `"}`)}
	d := Decision{RequestID: request, Kind: AdoptException, ExecutedBy: Unknown, Exception: &Exception{Proposal: "p", Run: "r"}, Outputs: []Ref{{Kind: "adoption", ID: "a", SHA256: fs.Hash(f.Data)}}}
	return ready(filled(d), f)
}

// legacy is an adoption through the entry that has no preview. Its index is about
// the adoption.
func legacy(request string) *Intent {
	in := adoption(request)
	in.Decision.Entry, in.Decision.PreviewSHA256 = EntryLegacy, nil
	out := in.Decision.Outputs[0]
	in.Index = &File{Path: IndexFile("adoption", request), Data: encode(map[string]any{"request_id": request, "id": out.ID, "complete": true, "planned": []string{in.Decision.ID}, "result_sha256": out.SHA256, "decision_sha256": fs.Hash(encode(in.Decision))})}
	return in
}

func passage(request string) *Intent {
	f := File{"notes/t01@synthetic/main/n/v3.json", []byte(`{"decision_request_id":"` + request + `"}`)}
	d := Decision{RequestID: request, Kind: AdoptText, Outputs: []Ref{{Kind: "note", File: f.Path, Version: 3, SHA256: fs.Hash(f.Data)}},
		Text: &Text{SourceNote: NoteKey{"side", "n"}, SourceVersion: 1, SourceEnd: 2, TargetNote: NoteKey{"main", "n"}, TargetBaseVersion: 2, TargetStart: 4, TargetEnd: 4, Op: "insert"}}
	return ready(filled(d), f)
}

func withdrawal(request, target string) *Intent {
	in := filled(Decision{RequestID: request, Kind: Withdraw, Withdraw: &Withdrawal{TargetDecision: target, Carried: []Item{}, NotCarried: []Item{}}})
	in.Decision.At = "2025-01-01T00:00:00.5Z"
	return ready(in)
}

// commit records a decision and closes it.
func commit(t *testing.T, r *os.Root, in *Intent) {
	t.Helper()
	must(t, in.record(r, nil))
	must(t, r.WriteFile(in.Index.Path, in.Index.Data, 0600))
	must(t, Close(r))
}

func content(t *testing.T, r *os.Root, name string) string {
	t.Helper()
	b, e := r.ReadFile(name)
	if errors.Is(e, os.ErrNotExist) {
		return ""
	}
	must(t, e)
	return string(b)
}

// Whoever comes next finds either nothing or the whole decision.
func TestInterruptedCommit(t *testing.T) {
	for _, stage := range []string{"decision-intent", "decision-output", "decision-recorded"} {
		t.Run(stage, func(t *testing.T) {
			r, in := root(t), choice("one")
			if e := in.record(r, func(s string) error {
				if s == stage {
					return errCut
				}
				return nil
			}); !errors.Is(e, errCut) {
				t.Fatal(e)
			}
			must(t, r.WriteFile("decisions/.tmp-"+in.Decision.ID+".json", []byte("{"), 0600))
			if e := rejection("two").record(r, nil); !errors.Is(e, ErrDamaged) {
				t.Fatal("started another decision before the first was complete", e)
			}
			for range 2 {
				must(t, Reconcile(r, stopped(nil)))
				got, e := Load(r, in.Decision.ID)
				must(t, e)
				if string(encode(got)) != string(encode(in.Decision)) {
					t.Fatal(got)
				}
				for _, f := range append(in.Files, *in.Index) {
					if content(t, r, f.Path) != string(f.Data) {
						t.Fatal(f.Path)
					}
				}
			}
			commit(t, r, rejection("two"))
		})
	}
}

// The intent is lost. What was written for it still shows that there was a
// decision, so nobody goes on as if there had been none.
func TestLostIntent(t *testing.T) {
	made := map[string]func(string) *Intent{"decision": choice, "exception": adoption, "without a preview": legacy, "passage": passage, "deferral": rejection}
	for kind, make := range made {
		for _, stage := range []string{"decision-intent", "decision-output", "decision-recorded", "finished", "finished, no decision"} {
			r, in := root(t), make("one")
			if stage == "decision-output" && len(in.Files) == 0 {
				continue
			}
			if strings.HasPrefix(stage, "finished") {
				commit(t, r, in)
			} else if e := in.record(r, func(s string) error {
				if s == stage {
					return errCut
				}
				return nil
			}); !errors.Is(e, errCut) {
				t.Fatal(kind, stage, e)
			}
			must(t, r.Remove(intentFile("one")))
			if stage == "finished, no decision" {
				must(t, r.Remove(Path(in.Decision.ID)))
			}
			before := map[string]string{}
			for _, name := range []string{open, in.Index.Path, Path(in.Decision.ID)} {
				before[name] = content(t, r, name)
			}
			if stage == "decision-intent" {
				// Nothing shows of it yet, so the same request may start again.
				if all, e := All(r); e != nil || len(all) != 0 {
					t.Error(kind, stage, all, e)
				}
				must(t, Reconcile(r, nil))
				commit(t, r, make("one"))
				if all, e := All(r); e != nil || len(all) != 1 {
					t.Error(kind, stage, all, e)
				}
				continue
			}
			for range 2 {
				if e := Reconcile(r, nil); before[open] != "" && !errors.Is(e, ErrDamaged) {
					t.Error(kind, stage, "settled", e)
				}
			}
			if all, e := All(r); !errors.Is(e, ErrDamaged) {
				t.Error(kind, stage, "read", all, e)
			}
			if _, e := Holds(r); !errors.Is(e, ErrDamaged) {
				t.Error(kind, stage, "holds", e)
			}
			for name, text := range before {
				if content(t, r, name) != text {
					t.Error(kind, stage, "changed", name)
				}
			}
			if known, e := Known(r, "one"); e != nil || !known {
				t.Error(kind, stage, "forgotten", known, e)
			}
			if e := Commit(r, make("one"), nil); !errors.Is(e, ErrDamaged) {
				t.Error(kind, stage, "decided again", e)
			}
		}
	}
}

// An index is no trace of a decision while its request got no further, or if it
// is from before decisions existed.
func TestIndexAlone(t *testing.T) {
	for name, c := range map[string]struct {
		file, index string
		files       map[string]string
		damaged     bool
	}{
		"allocated":          {"decision/one", `{"request_id":"one","id":"x","complete":false,"planned":["notes/t01@synthetic/main/n/v3.json"]}`, nil, false},
		"no files":           {"decision/one", `{"request_id":"one","id":"x","complete":false}`, nil, false},
		"taken by another":   {"decision/one", `{"request_id":"one","id":"x","complete":false,"planned":["notes/t01@synthetic/main/n/v3.json"]}`, map[string]string{"notes/t01@synthetic/main/n/v3.json": `{"decision_request_id":"two"}`}, false},
		"an ordinary note":   {"decision/one", `{"request_id":"one","id":"x","complete":false,"planned":["notes/t01@synthetic/main/n/v3.json"]}`, map[string]string{"notes/t01@synthetic/main/n/v3.json": `{"decision_request_id":""}`}, false},
		"published":          {"decision/one", `{"request_id":"one","id":"x","complete":false,"planned":["notes/t01@synthetic/main/n/v3.json"]}`, map[string]string{"notes/t01@synthetic/main/n/v3.json": `{"decision_request_id":"one"}`}, true},
		"cannot be told":     {"decision/one", `{"request_id":"one","id":"x","complete":false,"planned":["notes/t01@synthetic/main/n/v3.json"]}`, map[string]string{"notes/t01@synthetic/main/n/v3.json": `{`}, true},
		"finished":           {"decision/one", `{"request_id":"one","id":"x","complete":true}`, nil, true},
		"unreadable":         {"decision/one", `{`, nil, true},
		"of another request": {"decision/one", `{"request_id":"two","id":"x","complete":false}`, nil, true},
		"earlier":            {"adoption/one", `{"request_id":"one","id":"a","complete":true}`, map[string]string{"adoptions/a.json": `{}`}, false},
		"earlier, open":      {"adoption/one", `{"request_id":"one","id":"a","complete":false}`, map[string]string{"adoptions/a.json": `{}`}, false},
		"adopted":            {"adoption/one", `{"request_id":"one","id":"a","complete":true,"decision_sha256":"` + zeros + `"}`, nil, true},
		"adopted, open":      {"adoption/one", `{"request_id":"one","id":"a","complete":false,"planned":["dec-x"]}`, map[string]string{"adoptions/a.json": `{"decision_request_id":"one"}`}, true},
	} {
		r := root(t)
		must(t, r.MkdirAll("http-requests/"+path.Dir(c.file), 0700))
		must(t, r.WriteFile("http-requests/"+c.file+".json", []byte(c.index), 0600))
		for file, text := range c.files {
			must(t, r.MkdirAll(path.Dir(file), 0700))
			must(t, r.WriteFile(file, []byte(text), 0600))
		}
		commit(t, r, rejection("other"))
		if all, e := All(r); errors.Is(e, ErrDamaged) != c.damaged || e == nil && len(all) != 1 {
			t.Error(name, all, e)
		}
	}
}

func TestNothingPromised(t *testing.T) {
	r := root(t)
	must(t, r.MkdirAll("decisions/intents", 0700))
	must(t, r.WriteFile(open, encode(marker{RequestID: "one"}), 0600))
	must(t, r.WriteFile("decisions/intents/.tmp-one.json", []byte("{"), 0600))
	must(t, Reconcile(r, stopped(nil)))
	commit(t, r, rejection("one"))
	if e := rejection("one").record(r, nil); !errors.Is(e, ErrDamaged) {
		t.Fatal("one request made two decisions", e)
	}
}

// stopped stands for the job store, which asks work to stop.
func stopped(e error) func(Decision) error { return func(Decision) error { return e } }

// A deferral stays open until the work in its scope was asked to stop. Whoever
// cannot ask leaves it to the next.
func TestOpenHold(t *testing.T) {
	r, in := root(t), rejection("one")
	if e := in.record(r, func(string) error { return errCut }); !errors.Is(e, errCut) {
		t.Fatal(e)
	}
	open := func() string { t.Helper(); s, e := Unfinished(r); must(t, e); return s }
	for range 2 {
		must(t, Reconcile(r, nil))
		if _, e := Load(r, in.Decision.ID); e != nil || open() != "one" {
			t.Fatal(open(), e)
		}
	}
	if e := Reconcile(r, stopped(errCut)); !errors.Is(e, errCut) || open() != "one" {
		t.Fatal(open(), e)
	}
	n := 0
	for range 2 {
		must(t, Reconcile(r, func(d Decision) error { n++; return nil }))
	}
	if n != 1 || open() != "" {
		t.Fatal(n, open())
	}
	// Any other decision is complete once it is written.
	if e := choice("two").record(r, func(string) error { return errCut }); !errors.Is(e, errCut) {
		t.Fatal(e)
	}
	must(t, Reconcile(r, nil))
	if open() != "" {
		t.Fatal(open())
	}
}

// Completing a decision must not hide a file that somebody changed.
func TestDamagedIntent(t *testing.T) {
	const file, given = "decisions/intents/one.json", "http-requests/decision/one.json"
	index := func(r *os.Root) string { b, _ := r.ReadFile(given); return string(b) }
	alone := func(old, next string) func(*testing.T, *os.Root) {
		return func(t *testing.T, r *os.Root) {
			t.Helper()
			text := content(t, r, file)
			if strings.Count(text, old) < 1 {
				t.Fatal("nothing to change", old, text)
			}
			must(t, r.WriteFile(file, []byte(strings.Replace(text, old, next, 1)), 0600))
		}
	}
	// The marker fits, so that only the intent itself is wrong.
	marked := func(damage func(*testing.T, *os.Root)) func(*testing.T, *os.Root) {
		return func(t *testing.T, r *os.Root) {
			t.Helper()
			damage(t, r)
			must(t, r.WriteFile(open, encode(marker{"one", fs.Hash([]byte(content(t, r, file)))}), 0600))
		}
	}
	rewrite := func(old, next string) func(*testing.T, *os.Root) { return marked(alone(old, next)) }
	for name, damage := range map[string]func(*testing.T, *os.Root){
		"output": func(t *testing.T, r *os.Root) {
			must(t, r.MkdirAll("mainline/t01@synthetic", 0700))
			must(t, r.WriteFile("mainline/t01@synthetic/v1.json", []byte("{}"), 0600))
		},
		"intent":          func(t *testing.T, r *os.Root) { must(t, r.WriteFile(file, []byte("{"), 0600)) },
		"marker":          func(t *testing.T, r *os.Root) { must(t, r.WriteFile(open, []byte("../x"), 0600)) },
		"other promise":   func(t *testing.T, r *os.Root) { must(t, r.WriteFile(open, encode(marker{"one", zeros}), 0600)) },
		"other request":   alone(`"content_sha256":"0`, `"content_sha256":"1`),
		"index":           func(t *testing.T, r *os.Root) { must(t, r.WriteFile(given, []byte("{}"), 0600)) },
		"no index":        func(t *testing.T, r *os.Root) { must(t, r.Remove(given)) },
		"changed content": rewrite(`{"n":"one"}`, `{"n":"two"}`),
		"changed path":    rewrite(`"path":"mainline/t01@synthetic/v2.json"`, `"path":"mainline/t01@synthetic/v3.json"`),
		"no files":        rewrite(`{"path":"mainline/t01@synthetic/v1.json",`, `{"path":"",`),
		"other index": marked(func(t *testing.T, r *os.Root) {
			alone(`http-requests/decision/one.json`, `http-requests/adoption/one.json`)(t, r)
			must(t, r.MkdirAll("http-requests/adoption", 0700))
			must(t, r.WriteFile("http-requests/adoption/one.json", []byte(content(t, r, given)), 0600))
		}),
		"index of two": rewrite(zeros+`","id":"dec-`, zeros+`","id":"dec-0`),
		"open index":   rewrite(`{"complete":true`, `{"complete":false`),
		"other reason": rewrite(`合成`, `另一`),
		// The index knows of the file, but the decision does not.
		"extra file": marked(func(t *testing.T, r *os.Root) {
			in := choice("one")
			must(t, r.WriteFile(file, encode(ready(NewIntent(in.Decision), append(in.Files, File{"adoptions/x.json", []byte("{}")})...)), 0600))
		}),
		"missing file": marked(func(t *testing.T, r *os.Root) {
			in := choice("one")
			must(t, r.WriteFile(file, encode(ready(NewIntent(in.Decision), in.Files[0])), 0600))
		}),
	} {
		t.Run(name, func(t *testing.T) {
			r := root(t)
			if e := choice("one").record(r, func(string) error { return errCut }); !errors.Is(e, errCut) {
				t.Fatal(e)
			}
			damage(t, r)
			before := index(r)
			if e := Reconcile(r, stopped(nil)); !errors.Is(e, ErrDamaged) {
				t.Fatal(e)
			}
			if all, e := All(r); !errors.Is(e, ErrDamaged) {
				t.Fatal(all, e)
			}
			if _, e := r.Lstat(Path(ID("one"))); !errors.Is(e, os.ErrNotExist) || index(r) != before {
				t.Fatal("completed", e)
			}
		})
	}
}

// What a decision has to say depends on its kind. The same check applies when it
// is written, when it is completed and when it is read.
func TestIncomplete(t *testing.T) {
	hold := func(d *Decision) *Hold { d.Hold = new(*d.Hold); return d.Hold }
	line := func(change func(*Choice)) func(*Decision) {
		return func(d *Decision) { d.Mainline = new(*d.Mainline); change(d.Mainline) }
	}
	for name, c := range map[string]struct {
		in     *Intent
		change func(*Decision)
	}{
		"nothing":         {rejection("one"), func(d *Decision) { d.Hold = nil }},
		"two contents":    {rejection("one"), func(d *Decision) { d.Mainline = &Choice{Run: "r", Scope: "all"} }},
		"also withdraws":  {rejection("one"), func(d *Decision) { d.Withdraw = &Withdrawal{TargetDecision: ID("zero")} }},
		"other kind":      {rejection("one"), func(d *Decision) { d.Kind = Withdraw }},
		"unknown kind":    {rejection("one"), func(d *Decision) { d.Kind = "suggest" }},
		"no scope":        {rejection("one"), func(d *Decision) { hold(d).Impact.Scope = "" }},
		"unknown scope":   {rejection("one"), func(d *Decision) { hold(d).Impact.Scope = "study" }},
		"no scope id":     {rejection("one"), func(d *Decision) { hold(d).Impact.ID = "" }},
		"no claim":        {rejection("one"), func(d *Decision) { hold(d).ClaimSHA256 = "" }},
		"no target":       {rejection("one"), func(d *Decision) { hold(d).Target = Ref{} }},
		"target content":  {rejection("one"), func(d *Decision) { hold(d).Target.SHA256 = "" }},
		"no condition":    {rejection("one"), func(d *Decision) { d.Kind = Defer }},
		"work in a file":  {rejection("one"), func(d *Decision) { d.Outputs = []Ref{pinned("adoption", "x")} }},
		"work, no state":  {rejection("one"), func(d *Decision) { d.Outputs = []Ref{{Kind: "job", ID: "job-x"}} }},
		"nobody":          {rejection("one"), func(d *Decision) { d.DecidedBy = " " }},
		"nobody proposed": {rejection("one"), func(d *Decision) { d.ProposedBy = "" }},
		"no reason":       {rejection("one"), func(d *Decision) { d.Reason = "" }},
		"no study":        {rejection("one"), func(d *Decision) { d.Study.ID = "" }},
		"no time":         {rejection("one"), func(d *Decision) { d.At = "yesterday" }},
		"no entry":        {rejection("one"), func(d *Decision) { d.Entry = "" }},
		"no preview":      {rejection("one"), func(d *Decision) { d.PreviewSHA256 = nil }},
		"nothing seen":    {rejection("one"), func(d *Decision) { d.Seen = nil }},
		"evidence":        {rejection("one"), func(d *Decision) { d.Evidence = []Ref{{Kind: "run", ID: "r"}} }},
		"no evidence":     {rejection("one"), func(d *Decision) { d.Evidence = nil }},
		"other entry":     {rejection("one"), func(d *Decision) { d.Entry, d.PreviewSHA256 = EntryLegacy, nil }},
		"thought, claim":  {doubt("one"), func(d *Decision) { hold(d).ClaimSHA256 = zeros }},
		"thought, file":   {doubt("one"), func(d *Decision) { hold(d).Target.File = "reasoning/t01@real/hypotheses/h/v1.json" }},
		"thought, scope":  {doubt("one"), func(d *Decision) { hold(d).Impact.Scope = "finding" }},
		"thought, other":  {doubt("one"), func(d *Decision) { hold(d).Impact.ID = "g" }},
		"thought, branch": {doubt("one"), func(d *Decision) { hold(d).Impact = Impact{"branch", "base"} }},
		"no output":       {choice("one"), func(d *Decision) { d.Outputs = []Ref{} }},
		"one too many":    {choice("one"), func(d *Decision) { d.Outputs = append(d.Outputs, d.Outputs[1]) }},
		"other output":    {choice("one"), func(d *Decision) { d.Outputs = []Ref{pinned("adoption", "x")} }},
		"other study":     {choice("one"), func(d *Decision) { d.Study.ID = "t02" }},
		"twin study":      {choice("one"), func(d *Decision) { d.Study.Synthetic = false }},
		"no kind in path": {choice("one"), func(d *Decision) { d.Outputs[0].File = "mainline/t01/v1.json" }},
		"other version":   {choice("one"), line(func(c *Choice) { c.BaseVersion = 2 })},
		"no run":          {choice("one"), line(func(c *Choice) { c.Run = "" })},
		"no range":        {choice("one"), line(func(c *Choice) { c.Scope = "" })},
		"no executor":     {adoption("one"), func(d *Decision) { d.ExecutedBy = "" }},
		"no proposal":     {adoption("one"), func(d *Decision) { d.Exception.Proposal = "" }},
		"nothing adopted": {adoption("one"), func(d *Decision) { d.Exception.Run = "" }},
		"no adoption":     {adoption("one"), func(d *Decision) { d.Outputs = []Ref{} }},
		"two adoptions":   {adoption("one"), func(d *Decision) { d.Outputs = append(d.Outputs, d.Outputs[0]) }},
		"other note":      {passage("one"), func(d *Decision) { d.Text.TargetNote.Node = "other" }},
		"no source":       {passage("one"), func(d *Decision) { d.Text.SourceVersion = 0 }},
		"no passage":      {passage("one"), func(d *Decision) { d.Text.SourceEnd = 0 }},
		"other place":     {passage("one"), func(d *Decision) { d.Text.TargetEnd = 5 }},
		"other way":       {passage("one"), func(d *Decision) { d.Text.Op = "append" }},
		"itself":          {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw = &Withdrawal{TargetDecision: d.ID} }},
		"nothing ended":   {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw = &Withdrawal{} }},
		"no such":         {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw = &Withdrawal{TargetDecision: ID("none")} }},
		"ends the end":    {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw.TargetDecision = ID("back") }},
		"no way back":     {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw.TargetDecision = ID("line") }},
		"of elsewhere":    {withdrawal("one", ID("zero")), func(d *Decision) { d.Study.ID = "t02" }},
		"point":           {withdrawal("one", ID("zero")), func(d *Decision) { d.Withdraw = &Withdrawal{TargetDecision: ID("zero"), FromPoint: &Ref{Kind: "note"}} }},
	} {
		r := root(t)
		if c.in.Decision.Withdraw != nil {
			for _, in := range []*Intent{rejection("zero"), rejection("gone"), withdrawal("back", ID("gone")), choice("line")} {
				commit(t, r, in)
			}
		}
		if !c.in.valid(r) {
			t.Fatal(name, "is not whole before the change")
		}
		whole := encode(c.in)
		var bad Intent
		must(t, json.Unmarshal(whole, &bad))
		c.change(&bad.Decision)
		if string(encode(bad)) == string(whole) {
			t.Fatal(name, "changes nothing")
		}
		bad.Study = bad.Decision.Study
		// The files and the index fit, so that only the decision is wrong.
		planned := []string{}
		bad.Files = []File{}
		for _, out := range bad.Decision.Outputs {
			for _, f := range c.in.Files {
				if name, _ := out.Path(); name == f.Path {
					bad.Files, planned = append(bad.Files, f), append(planned, name)
				}
			}
		}
		index := map[string]any{}
		must(t, json.Unmarshal(bad.Index.Data, &index))
		index["planned"] = planned
		index["result_sha256"] = fs.Hash(encode(bad.Decision))
		bad.Index.Data = encode(index)
		if e := bad.record(r, nil); !errors.Is(e, ErrInvalid) {
			t.Error(name, "written", e)
		}
		must(t, r.MkdirAll("decisions/intents", 0700))
		must(t, r.WriteFile(open, encode(marker{"one", fs.Hash(encode(bad))}), 0600))
		must(t, r.WriteFile("decisions/intents/one.json", encode(bad), 0600))
		if e := Reconcile(r, stopped(nil)); !errors.Is(e, ErrDamaged) {
			t.Error(name, "completed", e)
		}
		must(t, r.WriteFile(Path(bad.Decision.ID), encode(bad.Decision), 0600))
		if all, e := All(r); !errors.Is(e, ErrDamaged) {
			t.Error(name, "read", all, e)
		}
	}
}

func TestEffective(t *testing.T) {
	r := root(t)
	for _, in := range []*Intent{rejection("one"), rejection("two"), withdrawal("back", ID("one"))} {
		commit(t, r, in)
	}
	all, e := All(r)
	must(t, e)
	if len(all) != 3 || all[2].ID != ID("back") {
		t.Fatal(all)
	}
	if held := all.Holds(); len(held) != 1 || held[0].ID != ID("two") {
		t.Fatal(held)
	}
	if by := all.WithdrawnBy(ID("one")); by != ID("back") {
		t.Fatal(by)
	}
	if len(all.Of(Study{ID: "t01", Synthetic: false})) != 0 {
		t.Fatal("a study and its synthetic twin were mixed")
	}
	if e := withdrawal("again", ID("back")).record(r, nil); !errors.Is(e, ErrInvalid) {
		t.Fatal("ended a withdrawal", e)
	}
	again := withdrawal("again", ID("one"))
	commit(t, r, again)
	if all, e = All(r); !errors.Is(e, ErrDamaged) {
		t.Fatal("ended twice", all, e)
	}
	for _, name := range []string{Path(ID("again")), intentFile("again"), again.Index.Path} {
		must(t, r.Remove(name))
	}
	_, e = All(r)
	must(t, e)
	must(t, r.WriteFile(Path("dec-x"), []byte("{}"), 0600))
	if _, e = All(r); !errors.Is(e, ErrDamaged) {
		t.Fatal(e)
	}
}

func TestReferences(t *testing.T) {
	named := map[string]bool{}
	for want, ref := range map[string]Ref{
		"runs/r/run.json":                     {Kind: "run", ID: "r"},
		"proposals/p/proposal.json":           {Kind: "proposal", ID: "p"},
		"selections/s/selection.json":         {Kind: "selection", ID: "s"},
		"sweeps/s/sweep.json":                 {Kind: "sweep", ID: "s"},
		"adoptions/a.json":                    {Kind: "adoption", ID: "a"},
		"decisions/d.json":                    {Kind: "decision", ID: "d"},
		"authorizations/a/authorization.json": {Kind: "authorization", ID: "a"},
		"jobs/j/job.json":                     {Kind: "job", ID: "j"},
		"tasks/t/task.json":                   {Kind: "task", ID: "t"},
		"comparisons/c.json":                  {Kind: "comparison", ID: "c"},
		"proposals/p/previews/2/preview.json": {Kind: "preview", ID: "p", Version: 2},
		"notes/t01@synthetic/base/n/v3.json":  {Kind: "note", File: "notes/t01@synthetic/base/n/v3.json", Version: 3},
		"notes/t01@real/base/n/v3.json":       {Kind: "note", File: "notes/t01@real/base/n/v3.json", Version: 3},
		"mainline/t01@synthetic/v1.json":      {Kind: "mainline", File: "mainline/t01@synthetic/v1.json", Version: 1},
		"mainline/t01@real/v2.json":           {Kind: "mainline", File: "mainline/t01@real/v2.json", Version: 2},
		"judgments/j/v1.json":                 {Kind: "judgment", ID: "j", Version: 1},

		"reasoning/t01@synthetic/hypotheses/h/v2.json": Thought(Study{ID: "t01", Synthetic: true}, "hypothesis", "h", 2, ""),
		"reasoning/t01@real/explanations/x/v1.json":    {Kind: "explanation", ID: "x", File: "reasoning/t01@real/explanations/x/v1.json", Version: 1},
		"reasoning/t01@real/findings/f/v1.json":        {Kind: "finding", ID: "f", File: "reasoning/t01@real/findings/f/v1.json", Version: 1},
	} {
		if got, e := ref.Path(); e != nil || got != want {
			t.Error(got, e)
		}
		named[ref.Kind] = true
	}
	if got := Kinds(); !slices.Equal(got, slices.Sorted(maps.Keys(named))) {
		t.Error(got)
	}
	for _, ref := range []Ref{{Kind: "run", ID: "../x"}, {Kind: "secret", ID: "x"}, {Kind: "preview", ID: "p"}, {Kind: "run", ID: "r", Version: 1},
		{Kind: "note", File: "notes/../jobs/v1.json", Version: 1}, {Kind: "note", File: "jobs/v1.json", Version: 1}, {Kind: "note"}, {Kind: "note", ID: "n"}, {Kind: "mainline", Version: 1}, {Kind: "judgment", ID: "j"}, {Kind: "note", File: "notes/t01@synthetic/base/n/v3.json", Version: 2}, {Kind: "run", ID: "r", File: "notes/v1.json", Version: 1},
		{Kind: "note", File: "notes/t01/base/n/v1.json", Version: 1}, {Kind: "note", File: "notes/t01@twin/base/n/v1.json", Version: 1}, {Kind: "note", File: "notes/t01@real/n/v1.json", Version: 1}, {Kind: "note", File: "notes/t01@real/x/base/n/v1.json", Version: 1}, {Kind: "note", File: "notes/t01@real/t01@real/n/v1.json", Version: 1},
		{Kind: "mainline", File: "mainline/t01/v1.json", Version: 1}, {Kind: "mainline", File: "mainline/@real/v1.json", Version: 1}, {Kind: "mainline", File: "mainline/t01@twin/v1.json", Version: 1}, {Kind: "mainline", File: "mainline/x/t01@real/v1.json", Version: 1}, {Kind: "note", File: "mainline/t01@real/v1.json", Version: 1},
		{Kind: "hypothesis", ID: "h", Version: 1}, {Kind: "hypothesis", File: "reasoning/t01@real/hypotheses/h/v1.json", Version: 1}, {Kind: "hypothesis", ID: "h", File: "reasoning/t01@real/hypotheses/h/v1.json"}, {Kind: "hypothesis", ID: "h", File: "reasoning/t01@real/hypotheses/g/v1.json", Version: 1}, {Kind: "hypothesis", ID: "h", File: "reasoning/t01@real/hypotheses/h/v2.json", Version: 1},
		{Kind: "finding", ID: "h", File: "reasoning/t01@real/hypotheses/h/v1.json", Version: 1}, {Kind: "hypothesis", ID: "../h", File: "reasoning/t01@real/hypotheses/../h/v1.json", Version: 1}, {Kind: "hypothesis", ID: "h", File: "reasoning/t01/hypotheses/h/v1.json", Version: 1}} {
		if got, e := ref.Path(); e == nil {
			t.Error("accepted", ref, got)
		}
	}
}

func TestSee(t *testing.T) {
	r := root(t)
	study, twin := Study{ID: "study", Synthetic: true}, Study{ID: "study", Synthetic: false}
	if s, e := See(r, study); e != nil || s.Events != 0 || s.Objects == nil {
		t.Fatal(s, e)
	}
	must(t, r.MkdirAll("sessions/study@synthetic", 0700))
	view := func(seq int, run string) string {
		return fmt.Sprintf(`{"seq":%d,"type":"view","study":{"id":"study","synthetic":true},"pos":{"place":{"branch":"base","run":%q,"run_sha256":"1","map":"tree","object":{"kind":"run","id":%q,"version":"1"}},"version":0}}`, seq, run, run) + "\n"
	}
	log := view(1, "a") + view(2, "b") + `{"seq":3,"type":"leave","study":{"id":"study","synthetic":true}}` + "\n" + view(4, "a")
	put := func(text string) { must(t, r.WriteFile("sessions/study@synthetic/activity.jsonl", []byte(text), 0600)) }
	put(log + view(5, "c")[:20])
	s, e := See(r, study)
	must(t, e)
	if s.Events != 4 || len(s.Objects) != 2 || s.Objects[0].Run != "b" || s.Objects[0].Seq != 2 || s.Objects[1].Run != "a" || s.Objects[1].Seq != 4 || s.Objects[1].Object.Version != "1" {
		t.Fatalf("%+v", s)
	}
	if s, e = See(r, twin); e != nil || s.Events != 0 || len(s.Objects) != 0 {
		t.Fatalf("the real study of the same id: %+v %v", s, e)
	}
	for _, bad := range []string{log + view(6, "c"), log + "{\n", strings.Replace(log, "true", "false", 1), strings.Replace(log, `"study":{"id":"study","synthetic":true},`, "", 1)} {
		put(bad)
		if _, e = See(r, study); !errors.Is(e, ErrDamaged) {
			t.Fatal(e)
		}
	}
	put(log)
	// The real study says its kind as well.
	must(t, r.MkdirAll("sessions/study@real", 0700))
	real := strings.ReplaceAll(log, `"synthetic":true`, `"synthetic":false`)
	for text, whole := range map[string]bool{real: true, strings.Replace(real, `,"synthetic":false`, "", 1): false, strings.Replace(real, `"synthetic":false`, `"synthetic":null`, 1): false} {
		must(t, r.WriteFile("sessions/study@real/activity.jsonl", []byte(text), 0600))
		if s, e = See(r, twin); whole && (e != nil || s.Events != 4) || !whole && !errors.Is(e, ErrDamaged) {
			t.Fatal(whole, s, e)
		}
	}
	must(t, r.Mkdir("sessions/old", 0700))
	for _, s := range []Study{study, twin} {
		if _, e = See(r, s); !errors.Is(e, ErrDamaged) || !strings.Contains(e.Error(), "sessions/old ") {
			t.Fatal(e)
		}
	}
}

// Every record of a complete decision is there and says the same. One that was
// changed or lost by itself shows, whichever it is.
func TestWholeDecision(t *testing.T) {
	other := func(t *testing.T, r *os.Root, name, old, next string) {
		t.Helper()
		text := content(t, r, name)
		if !strings.Contains(text, old) {
			t.Fatal("nothing to change", old, text)
		}
		must(t, r.WriteFile(name, []byte(strings.Replace(text, old, next, 1)), 0600))
	}
	files := map[string]string{"decision": Path(ID("one")), "intent": intentFile("one"), "index": "http-requests/decision/one.json", "output": "mainline/t01@synthetic/v2.json"}
	for name, file := range files {
		for _, lost := range []bool{false, true} {
			r := root(t)
			commit(t, r, choice("one"))
			commit(t, r, rejection("two"))
			if all, e := All(r); e != nil || len(all) != 2 {
				t.Fatal(all, e)
			}
			if lost {
				must(t, r.Remove(file))
			} else if name == "index" || name == "output" {
				other(t, r, file, `"`, ` "`)
			} else {
				other(t, r, file, `"decided_by":"tester"`, `"decided_by":"another"`)
			}
			if all, e := All(r); !errors.Is(e, ErrDamaged) {
				t.Error(name, lost, all, e)
			}
			if _, e := Load(r, ID("one")); e == nil {
				t.Error(name, lost, "loaded")
			}
			if _, e := Load(r, ID("two")); e != nil {
				t.Error(name, lost, "another decision", e)
			}
			// What can be told of the rest still holds.
			if holds, e := Holds(r); !errors.Is(e, ErrDamaged) || len(holds) != 1 || holds[0].ID != ID("two") {
				t.Error(name, lost, holds, e)
			}
		}
	}
}

// The index has a digest of the whole decision, whichever entry it belongs to. So
// a change of both of its copies shows as well.
func TestChangedTwice(t *testing.T) {
	for name, in := range map[string]*Intent{"decision": rejection("one"), "adoption": legacy("one")} {
		r := root(t)
		commit(t, r, in)
		if all, e := All(r); e != nil || len(all) != 1 {
			t.Fatal(name, all, e)
		}
		for _, file := range []string{Path(ID("one")), intentFile("one")} {
			text := content(t, r, file)
			must(t, r.WriteFile(file, []byte(strings.Replace(text, `"decided_by":"tester"`, `"decided_by":"another"`, 1)), 0600))
			if all, e := All(r); !errors.Is(e, ErrDamaged) {
				t.Error(name, file, all, e)
			}
		}
	}
}

// A decision does not take over a file that is there already.
func TestTakenOutput(t *testing.T) {
	r, in := root(t), choice("one")
	name := in.Files[1].Path
	must(t, r.MkdirAll(path.Dir(name), 0700))
	must(t, r.WriteFile(name, []byte("{}"), 0600))
	if e := in.record(r, nil); !errors.Is(e, ErrDamaged) {
		t.Fatal(e)
	}
	if all, e := All(r); e != nil || len(all) != 0 || content(t, r, name) != "{}" {
		t.Fatal(all, e)
	}
	must(t, r.Remove(name))
	commit(t, r, in)
	if all, e := All(r); e != nil || len(all) != 1 {
		t.Fatal(all, e)
	}
}

// Work stops for a deferral as long as one can tell what it covers, unless
// anything is left of a withdrawal. Its two copies may differ in all else, and one
// of them is enough if it is the one that was promised.
func TestDamagedHolds(t *testing.T) {
	const broken = "{"
	other := func(change func(*Decision)) (decision, intent string) {
		in := rejection("one")
		in.Decision.Hold = new(*in.Decision.Hold)
		change(&in.Decision)
		return string(encode(in.Decision)), string(encode(in))
	}
	reason, promisedReason := other(func(d *Decision) { d.Reason = "另一理由" })
	target, _ := other(func(d *Decision) { d.Hold.Target.ID = "q" })
	scope, promisedScope := other(func(d *Decision) { d.Hold.Impact.ID = "q" })
	kind, _ := other(func(d *Decision) { d.Hold.Impact.Scope = "task" })
	where, _ := other(func(d *Decision) { d.Study.ID = "t02" })
	for name, c := range map[string]struct {
		withdrawn bool
		files     map[string]string // what is there instead
		want      int
	}{
		"its promise is unreadable":      {false, map[string]string{intentFile("one"): broken}, 1},
		"its promise is lost":            {false, map[string]string{intentFile("one"): ""}, 1},
		"its promise has another reason": {false, map[string]string{intentFile("one"): promisedReason}, 1},
		"it has another reason":          {false, map[string]string{Path(ID("one")): reason}, 1},
		"it has another target":          {false, map[string]string{Path(ID("one")): target}, 1},
		"its promise covers another":     {false, map[string]string{intentFile("one"): promisedScope}, 0},
		"it covers another":              {false, map[string]string{Path(ID("one")): scope}, 0},
		"it covers another kind":         {false, map[string]string{Path(ID("one")): kind}, 0},
		"it is of another study":         {false, map[string]string{Path(ID("one")): where}, 0},
		"it is unreadable":               {false, map[string]string{Path(ID("one")): broken}, 1},
		"it is lost":                     {false, map[string]string{Path(ID("one")): ""}, 1},
		"only a changed promise is left": {false, map[string]string{Path(ID("one")): "", intentFile("one"): promisedScope}, 0},
		"only it is left":                {false, map[string]string{intentFile("one"): "", IndexFile("decision", "one"): ""}, 1},
		"only its promise is left":       {false, map[string]string{Path(ID("one")): "", IndexFile("decision", "one"): ""}, 1},
		"only it is left, and changed":   {false, map[string]string{Path(ID("one")): scope, intentFile("one"): ""}, 0},
		"withdrawn, another reason":      {true, map[string]string{Path(ID("one")): reason}, 0},
		"withdrawn, promise unreadable":  {true, map[string]string{intentFile("one"): broken}, 0},
		"withdrawal unreadable":          {true, map[string]string{Path(ID("back")): broken}, 0},
		"withdrawal, promise unreadable": {true, map[string]string{intentFile("back"): broken}, 0},
		"withdrawal lost":                {true, map[string]string{Path(ID("back")): ""}, 0},
	} {
		r := root(t)
		commit(t, r, rejection("one"))
		if c.withdrawn {
			commit(t, r, withdrawal("back", ID("one")))
		}
		if holds, e := Holds(r); e != nil || len(holds) != map[bool]int{false: 1}[c.withdrawn] {
			t.Fatal(name, holds, e)
		}
		for file, text := range c.files {
			if text == "" {
				must(t, r.Remove(file))
			} else {
				must(t, r.WriteFile(file, []byte(text), 0600))
			}
		}
		if holds, e := Holds(r); !errors.Is(e, ErrDamaged) || len(holds) != c.want {
			t.Error(name, holds, e)
		}
	}
}
