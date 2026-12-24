package refs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

var study = Study{ID: "t01", Synthetic: true}

type text struct {
	Text string `json:"text"`
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func is(t testing.TB, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}
func open(t testing.TB, dir string) *Journal {
	t.Helper()
	r, err := os.OpenRoot(dir)
	must(t, err)
	t.Cleanup(func() { r.Close() })
	return &Journal{Root: r}
}
func fresh(t testing.TB) *Journal { return open(t, t.TempDir()) }

func put(j *Journal, request, kind, id string, base int, content any) (Object, error) {
	r, err := j.Write(Request{Study: study, ID: request, Op: "put", Body: []any{kind, id, base, content}, By: Researcher(), Locks: []Lock{kinds[kind].lock}},
		func(tx *Tx) error { _, err := tx.Put(kind, id, base, content); return err })
	if err != nil {
		return Object{}, err
	}
	return r.Outputs[0], nil
}

// No kind has a version below zero, whichever file it would lead to.
func TestNegativeVersions(t *testing.T) {
	t.Parallel()
	j := open(t, t.TempDir())
	for _, kind := range []string{"dataset", "coding_suggestion", "definition"} {
		o, err := put(j, kind, kind, "x", 0, text{"一"})
		must(t, err)
		must(t, j.Read(study, []Lock{Library}, func(v *View) error {
			for _, version := range []int{0, -1, math.MinInt} {
				ref := o.Ref
				ref.Version += version
				if ref.Version > 0 || version == 0 {
					_, err := v.Resolve(ref)
					must(t, err)
					continue
				}
				_, err := v.Resolve(ref)
				is(t, err, ErrNotFound)
				_, err = v.Version(kind, "x", ref.Version)
				is(t, err, ErrNotFound)
			}
			return nil
		}))
	}
}

func TestVersions(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	one, err := put(j, "r1", "claim", "c", 0, text{"<甲>\u2028&"})
	must(t, err)
	two, err := put(j, "r2", "claim", "c", 1, text{"乙"})
	must(t, err)
	if one.Ref.Version != 1 || two.Ref.Version != 2 {
		t.Fatal("version numbers", one.Ref, two.Ref)
	}
	// The old reference keeps its content after a new version.
	for _, o := range []Object{one, two} {
		got, err := j.Resolve(o.Ref)
		must(t, err)
		if string(got.Content) != string(o.Content) {
			t.Fatalf("%s became %s", o.Content, got.Content)
		}
	}
	if x, err := Read[text](one); err != nil || x.Text != "<甲>\u2028&" {
		t.Fatal("content changed", x, err)
	}
	if x, err := Read[text](Object{Content: []byte(`{"text":"half","more":1}`)}); err == nil || x != (text{}) {
		t.Fatal("an answer with an error", x, err)
	}
	_, err = put(j, "r3", "claim", "c", 1, text{"丙"})
	var stale *Stale
	if !errors.As(err, &stale) || stale.Latest.Ref != two.Ref {
		t.Fatal("the refusal must carry the latest version", err)
	}
	_, err = put(j, "r4", "claim", "other", 3, text{})
	is(t, err, ErrNotFound)
	_, err = put(j, "r5", "claim", "Upper", 0, text{})
	is(t, err, ErrInvalid)

	bad := one.Ref
	bad.SHA256 = strings.Repeat("0", 64)
	_, err = j.Resolve(bad)
	is(t, err, ErrDigest)
	bad = one.Ref
	bad.Version = 9
	_, err = j.Resolve(bad)
	is(t, err, ErrNotFound)
	bad = one.Ref
	bad.Kind = "manuscript"
	_, err = j.Resolve(bad)
	is(t, err, ErrKind)
	_, err = Registry{"claim": j}.Resolve(bad)
	is(t, err, ErrKind)
	got, err := Registry{"claim": j}.Resolve(one.Ref)
	must(t, err)
	if got.Ref != one.Ref {
		t.Fatal("registry")
	}
	bad = one.Ref
	bad.Study.Synthetic = false
	is(t, j.Read(study, []Lock{Library}, func(v *View) error { _, err := v.Resolve(bad); return err }), ErrStudy)
	// The model lock says nothing about claims.
	if j.Read(study, []Lock{Models}, func(v *View) error { _, err := v.Resolve(one.Ref); return err }) == nil {
		t.Fatal("read without its lock")
	}
	must(t, os.WriteFile(j.Root.Name()+"/library/t01@synthetic/claims/c/v1.json", []byte(`{"text":"改"}`), 0600))
	_, err = j.Resolve(one.Ref)
	is(t, err, ErrDigest)
	// A study whose name differs only in case would share the folders.
	is(t, j.Read(Study{"T01", true}, []Lock{Models}, func(*View) error { return nil }), ErrInvalid)
	must(t, j.Read(Study{"t01", false}, []Lock{Models}, func(*View) error { return nil }))
}

func TestRawKinds(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	for i, kind := range []string{"import", "batch", "schema", "row_meaning", "dataset", "product", "join", "window", "issue", "template"} {
		o, err := put(j, fmt.Sprint("r-", i), kind, "x", 0, text{kind})
		must(t, err)
		got, err := j.Resolve(o.Ref)
		must(t, err)
		if x, err := Read[text](got); err != nil || x.Text != kind {
			t.Fatal(kind, x, err)
		}
		// The files of a batch or a dataset lie in a folder beside it.
		must(t, j.Root.MkdirAll(kinds[kind].parent(study)+"/x", 0700))
		must(t, j.Read(study, []Lock{Library}, func(v *View) error {
			ids, err := v.IDs(kind)
			if len(ids) != 1 || ids[0] != "x" {
				t.Fatal(kind, ids)
			}
			return err
		}))
		_, err = put(j, fmt.Sprint("again-", i), kind, "x", 0, text{"改"})
		var stale *Stale
		if !errors.As(err, &stale) || stale.Latest.Ref != o.Ref {
			t.Fatal(kind, "was replaced", err)
		}
	}
}

func TestCodingKinds(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	for i, kind := range []string{"definition", "coding_set", "coding_suggestion", "identity", "identity_judgment"} {
		o, err := put(j, fmt.Sprint("c-", i), kind, "x", 0, text{kind})
		must(t, err)
		if got, err := j.Resolve(o.Ref); err != nil || string(got.Content) != string(o.Content) {
			t.Fatal(kind, got, err)
		}
		_, err = put(j, fmt.Sprint("c-again-", i), kind, "x", 0, text{"改"})
		var stale *Stale
		if !errors.As(err, &stale) || stale.Latest.Ref != o.Ref {
			t.Fatal(kind, "was replaced", err)
		}
	}
	// Every dataset has a log of its own.
	for i, dataset := range []string{"a", "b", "a"} {
		_, err := j.Write(Request{Study: study, ID: fmt.Sprint("l-", i), Op: "log", By: Researcher(), Locks: []Lock{Library}}, func(tx *Tx) error {
			_, err := tx.Append("coding_log", dataset, func(seq int) any { return map[string]any{"seq": seq, "dataset": dataset} })
			return err
		})
		must(t, err)
	}
	must(t, j.Read(study, []Lock{Library}, func(v *View) error {
		a, err := v.Lines("coding_log", "a")
		must(t, err)
		b, err := v.Lines("coding_log", "b")
		if len(a) != 2 || len(b) != 1 || string(a[1]) != `{"dataset":"a","seq":2}` {
			t.Fatal(a, b)
		}
		return err
	}))
}

func TestRequests(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	first, err := put(j, "same", "idea", "i", 0, text{"原话"})
	must(t, err)
	_, err = put(j, "next", "idea", "i", 1, text{"新"})
	must(t, err)
	again, err := put(j, "same", "idea", "i", 0, text{"原话"})
	must(t, err)
	if !reflect.DeepEqual(first, again) {
		t.Fatal("a repeated request must return its first result", again)
	}
	_, err = put(j, "same", "idea", "i", 2, text{"别的"})
	is(t, err, ErrConflict)
	_, err = put(j, "SAME", "idea", "i", 2, text{"别的"})
	must(t, err)
	r := Request{Study: study, ID: "same", Op: "other", Body: []any{"idea", "i", 0, text{"原话"}}, By: Researcher(), Locks: []Lock{Library}}
	_, err = j.Write(r, nil)
	is(t, err, ErrConflict)
	r.By = Actor{}
	_, err = j.Write(r, nil)
	is(t, err, ErrInvalid)
	failed := errors.New("plan")
	r.ID, r.By = "none", Researcher()
	_, err = j.Write(r, func(tx *Tx) error {
		if _, err := tx.Put("idea", "half", 0, text{}); err != nil {
			return err
		}
		return failed
	})
	is(t, err, failed)
	must(t, j.Read(study, []Lock{Library}, func(v *View) error {
		ids, err := v.IDs("idea")
		if len(ids) != 1 {
			t.Error("a refused plan left something", ids)
		}
		return err
	}))
}

// Writers of the two locks do not wait for each other, yet one request id can
// only belong to one of them.
func TestContention(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for round := range 5 {
		id := fmt.Sprintf("r%d", round)
		var wg sync.WaitGroup
		errs := make([]error, 6)
		for i := range errs {
			j := open(t, dir)
			wg.Go(func() {
				if i%3 == 2 {
					errs[i] = j.Read(study, []Lock{Models, Library}, func(*View) error { return nil })
					return
				}
				kind := []string{"idea", "model"}[i%3]
				_, errs[i] = put(j, id, kind, id, 0, text{kind})
			})
		}
		wg.Wait()
		won := map[bool]int{}
		for i, err := range errs {
			if i%3 == 2 {
				must(t, err)
			} else if err != nil && !errors.Is(err, ErrConflict) {
				t.Fatal(err)
			} else {
				won[err == nil]++
			}
		}
		stored := 0
		must(t, open(t, dir).Read(study, []Lock{Library, Models}, func(v *View) error {
			for _, kind := range []string{"idea", "model"} {
				if _, err := v.Latest(kind, id); err == nil {
					stored++
				} else if !errors.Is(err, ErrNotFound) {
					return err
				}
			}
			return nil
		}))
		if won[true] != 2 || won[false] != 2 || stored != 1 {
			t.Fatal("one request id served two operations", won, stored)
		}
	}
}

func TestDecisions(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	claim, err := put(j, "c", "claim", "c", 0, text{"主张"})
	must(t, err)
	decide := func(id, kind string, by Actor, supersedes *string) (string, error) {
		r, err := j.Write(Request{Study: study, ID: id, Op: "decide", Body: supersedes, By: by, Locks: []Lock{Library}}, func(tx *Tx) error {
			_, err := tx.Decide(Decision{Kind: kind, Target: claim.Ref, Value: json.RawMessage(`true`), Reason: "理由", Supersedes: supersedes}, nil)
			return err
		})
		if err != nil {
			return "", err
		}
		return r.Decisions[0].Ref.ID, nil
	}
	_, err = decide("a", "claim_adopt", Assistant("job-1", "s1"), nil)
	is(t, err, ErrIdentity)
	first, err := decide("b", "claim_adopt", Researcher(), nil)
	must(t, err)
	_, err = decide("d", "claim_adopt", Researcher(), nil)
	is(t, err, ErrDecision)
	second, err := decide("e", "claim_adopt", Researcher(), &first)
	must(t, err)
	_, err = decide("f", "claim_adopt", Researcher(), &first)
	is(t, err, ErrDecision)
	_, err = decide("g", "review", Researcher(), nil)
	must(t, err)
	_, err = decide("h", "unknown", Researcher(), nil)
	is(t, err, ErrInvalid)
	must(t, j.Read(study, []Lock{Library}, func(v *View) error {
		all, err := v.Decisions("claim", "c")
		if err != nil {
			return err
		}
		d, err := v.Standing("claim_adopt", claim.Ref, nil)
		if len(all) != 3 || d == nil || d.Ref.ID != second || !d.By.IsResearcher() || d.Reason != "理由" {
			t.Error("chain", len(all), d)
		}
		return err
	}))
}

// A view can show outputs before anything is written, for a preview.
func TestWith(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	_, err := put(j, "r1", "claim", "c", 0, text{"甲"})
	must(t, err)
	must(t, j.Read(study, []Lock{Library}, func(v *View) error {
		next := Output{"claim", "c", 1, json.RawMessage(`{"text":"乙"}`)}
		seen, err := v.With(next)
		must(t, err)
		ref, err := next.Ref(study)
		must(t, err)
		if o, err := seen.Resolve(ref); err != nil || string(o.Content) != string(next.Content) {
			t.Error(o, err)
		}
		if o, err := v.Latest("claim", "c"); err != nil || o.Ref.Version != 1 {
			t.Error("the first view changed", o.Ref, err)
		}
		_, err = v.With(next, next)
		is(t, err, ErrInvalid)
		var stale *Stale
		if _, err = v.With(Output{"claim", "c", 0, next.Content}); !errors.As(err, &stale) {
			t.Error(err)
		}
		return nil
	}))
	if o, err := put(j, "r2", "claim", "c", 1, text{"丙"}); err != nil || o.Ref.Version != 2 {
		t.Fatal("the preview was written", o.Ref, err)
	}
}

func TestKeep(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	must(t, j.Keep(study, "files/a", []byte("one")))
	must(t, j.Keep(study, "files/a", []byte("two")))
	if b, err := j.Kept(study, "files/a"); err != nil || string(b) != "one" {
		t.Fatal(string(b), err)
	}
	_, err := j.Kept(study, "files/b")
	is(t, err, ErrNotFound)
}

func TestParse(t *testing.T) {
	t.Parallel()
	var out struct {
		Text  string `json:"text"`
		Items []text `json:"items"`
	}
	must(t, Parse([]byte(`{"text":"by","items":[{"text":"a"}]}`), &out))
	var fields *FieldError
	err := Parse([]byte(`{"text":"a","decided_by":"researcher","items":[{"text":"a","proposed_by":null}]}`), &out)
	if !errors.As(err, &fields) || !reflect.DeepEqual(fields.Fields, []string{"decided_by", "items.proposed_by"}) {
		t.Fatal(err)
	}
	for _, kind := range []string{"research_decision", "decision"} {
		err = Parse([]byte(`{"text":"a","items":[{"kind":"claim"},{"kind":"`+kind+`","id":"d"}]}`), &out)
		if !errors.As(err, &fields) || !reflect.DeepEqual(fields.Fields, []string{"items.kind"}) {
			t.Fatal(kind, err)
		}
	}
	// Who calls a package directly gets no further.
	j := fresh(t)
	for _, body := range []any{map[string]any{"sample": map[string]any{"by": "researcher"}}, []any{Ref{Kind: "decision", ID: "d"}}, json.RawMessage(`{"Decided_By":null}`)} {
		_, err = j.Write(Request{Study: study, ID: "r", Op: "op", Body: body, By: Researcher(), Locks: []Lock{Library}}, func(*Tx) error { t.Error("ran"); return nil })
		if !errors.As(err, &fields) || len(fields.Fields) != 1 {
			t.Error(body, err)
		}
	}
	// A judgment is made by the core or kept as a decision, whoever asks. The same
	// member with an open answer, and the answer elsewhere, are as good as any.
	for _, c := range []struct{ judged, open string }{
		{`"pass":true`, `"passes":true`}, {`"sufficient":false`, `"enough":false`}, {`"set_at":"2026-10-01"`, `"at":"2026-10-01"`},
		{`"set_seq":1`, `"seq":1`}, {`"seen":{"state":"complete"}`, `"show":{"state":"complete"}`}, {`"state":"pass"`, `"state":"untested"`},
		{`"state":"fail"`, `"state":"kept"`}, {`"verdict":"sufficient"`, `"verdict":"unreviewed"`}, {`"verdict":"insufficient"`, `"note":"insufficient"`},
		{`"discriminant":"pass"`, `"discriminant":{"test":"pass"}`}, {`"order_evidence":"sufficient"`, `"order_evidence":null`},
	} {
		name, _, _ := strings.Cut(c.judged[1:], `"`)
		for body, want := range map[string][]string{`{"rule":[{` + c.judged + `}]}`: {"rule." + name}, `{"rule":[{` + c.open + `}]}`: nil} {
			var out map[string]any
			errs := []error{Parse([]byte(body), &out)}
			ran := false
			_, err := j.Write(Request{Study: study, ID: "judged", Op: "op", Body: json.RawMessage(body), By: Researcher(), Locks: []Lock{Library}}, func(*Tx) error { ran = true; return io.EOF })
			if want == nil && err == io.EOF {
				err = nil
			}
			for _, err := range append(errs, err) {
				if fields = nil; errors.As(err, &fields) != (want != nil) || want == nil && err != nil || want != nil && !reflect.DeepEqual(fields.Fields, want) {
					t.Error(body, err)
				}
			}
			if ran != (want == nil) {
				t.Error("ran:", ran, body)
			}
		}
	}
	for _, bad := range []string{`{"text":"a","by":"researcher"}`, `{"text":"a","note":1}`, `{"text":"a","text":"b"}`, `{"Text":"a"}`, `{}{}`} {
		is(t, Parse([]byte(bad), &out), ErrInvalid)
	}
	for _, a := range []Actor{Researcher(), Assistant("job-1", "s1")} {
		b, err := json.Marshal(a)
		must(t, err)
		var back Actor
		must(t, json.Unmarshal(b, &back))
		if back != a {
			t.Fatal(string(b))
		}
	}
	if _, err := json.Marshal(Actor{}); err == nil {
		t.Fatal("an unnamed actor was written")
	}
}

// What an existing project holds is registered under the library lock.
func TestInventoryKinds(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	for kind, file := range map[string]string{
		"inventory": "inventories/t01@synthetic/start/v1.json", "oldtable": "oldtables/t01@synthetic/start/v1.json", "script_map": "script-map/t01@synthetic/v1.json",
	} {
		o, err := put(j, kind, kind, Sole, 0, text{kind})
		must(t, err)
		b, err := j.Root.ReadFile(file)
		must(t, err)
		if string(b) != string(o.Content) {
			t.Fatal(kind, string(b))
		}
		got, err := j.Resolve(o.Ref)
		must(t, err)
		if got.Ref != o.Ref {
			t.Fatal(got.Ref)
		}
	}
	_, err := put(j, "second", "script_map", "other", 0, text{})
	is(t, err, ErrInvalid)
}

func TestArchive(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	must(t, os.CopyFS(dir+"/src", os.DirFS("../../examples/p02-three-maps/t01")))
	line, code, err := baseline.Run(dir+"/src/base.manifest.json", dir+"/runs")
	must(t, err)
	if code != 0 {
		t.Fatal(line)
	}
	id := strings.Fields(line)[1]
	var digest string
	a := Archive{Runs: dir + "/runs", Trust: func(s Study, run, sha string) error {
		digest = sha
		if s != study {
			return ErrStudy
		}
		return nil
	}}
	_, err = a.Resolve(Ref{Study: study, Kind: "run", ID: id})
	is(t, err, ErrDigest)
	run := Ref{Study: study, Kind: "run", ID: id, SHA256: digest}
	got, err := a.Resolve(run)
	must(t, err)
	if got.Ref != run || !strings.Contains(string(got.Content), id) {
		t.Fatal("run content")
	}
	v, err := baseline.OpenVerified(dir + "/runs/" + id)
	must(t, err)
	defer v.Close()
	for _, f := range v.Manifest.Files {
		_, err := a.Resolve(Ref{Study: study, Kind: "script", ID: id + "/" + f.Path, SHA256: f.SHA256})
		if f.Role == "script" && err != nil || f.Role != "script" && !errors.Is(err, ErrNotFound) {
			t.Fatal(f.Role, err)
		}
	}
	other := run
	other.Study.Synthetic = false
	_, err = a.Resolve(other)
	is(t, err, ErrStudy)
	other = run
	other.ID = "run-none"
	_, err = a.Resolve(other)
	is(t, err, ErrNotFound)
}

// A request that left nothing to publish is known when it comes again.
func TestRequestWithoutOutputs(t *testing.T) {
	j := fresh(t)
	made := 0
	q := Request{Study: study, ID: "r", Op: "scan", Body: "a", By: Researcher(), Locks: []Lock{Papers}, Empty: true}
	send := func(q Request) (Result, error) {
		return j.Write(q, func(*Tx) error { made++; return nil })
	}
	_, known, err := j.Answered(q)
	must(t, err)
	if known {
		t.Fatal(known)
	}
	for range 2 {
		r, err := send(q)
		must(t, err)
		if len(r.Outputs) != 0 || made != 1 {
			t.Fatal(r.Outputs, made)
		}
	}
	_, known, err = j.Answered(q)
	must(t, err)
	if !known {
		t.Fatal(known)
	}
	q.Body = "b"
	_, err = send(q)
	is(t, err, ErrConflict)
	_, _, err = j.Answered(q)
	is(t, err, ErrConflict)
	// Without the word of the caller it is a mistake, as before.
	q.ID, q.Empty = "s", false
	_, err = send(q)
	is(t, err, ErrInvalid)
	_, known, err = j.Answered(q)
	must(t, err)
	if known {
		t.Fatal(known)
	}
}

func TestCoverageKind(t *testing.T) {
	t.Parallel()
	j := fresh(t)
	o, err := put(j, "r1", "coverage", "c", 0, text{"甲"})
	must(t, err)
	if got, err := j.Resolve(o.Ref); err != nil || got.Ref != o.Ref || kinds["coverage"].lock != Models {
		t.Fatal(got, err)
	}
	if name := kinds["coverage"].file(study, "c", 1); name != "coverage/"+study.Dir()+"/c/v1.json" {
		t.Fatal(name)
	}
}
