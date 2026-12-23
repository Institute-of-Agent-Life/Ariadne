package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestClassification(t *testing.T) {
	t.Parallel()
	for name, class := range map[string]Class{"policy/v1.json": Policy, "budget/hold": Budget, "egress/receipt": Egress, "undocumented": Unknown, "decisions/dec.json": Unknown, "tasks/t/steps/1": Task, "jobs/j/commitment.json": Job, "notes/x/b/n/v1.json": Note, "sessions/x/breakpoints/b/conflicts/1.json": Session} {
		if got := classify("workspace/"+name, []byte("{}")).class; got != class {
			t.Errorf("classification %s = %s want %s", name, got, class)
		}
	}
	c := newCatalog(Study{"t04", true})
	p := "workspace/tasks/stray/task.json"
	const text = `{"task_id":"stray","study":"t04"}`
	c.files[p] = classify(p, []byte(text))
	c.files[journal] = classify(journal, []byte(`{"seq":1,"type":"task","task_id":"stray","data":`+text+"}\n"))
	_, e := c.filter(Request{})
	verifyErr(t, e, Unclassified, p)
}

func scriptsTest(t *testing.T, shared *t04.Suite) {
	f := &t04.Suite{Runs: t.TempDir(), Work: t.TempDir(), Bin: shared.Bin, IDs: map[string]string{}, Oracle: shared.Oracle}
	marker := "PRIVATE_ORIGINAL_921"
	f.Add(t, "marked", "A", func(t *testing.T, s t04.Source) {
		s.Replace(t, "data/notices.csv", "合成通报 a01 2025-01 第1项，发现违规收集。", marker)
		s.Script(t, "import argparse", "# "+marker+"\nimport argparse")
	})
	q := Request{Share, Study{"t04", true}, Settings{SmallCellK: 5, FileNames: true, Scripts: true}, "合法 1"}
	_, e := Preview(f.Runs, f.Work, q)
	var bad *Error
	if !errors.As(e, &bad) || bad.Code != Restricted || bad.Line != 2 || len(bad.Paths) != 1 || bytes.Contains(t04.JSON(t, bad), []byte(marker)) {
		t.Fatalf("script disclosure %#v", e)
	}
	q.Settings.Scripts = false
	_, a := emit(t, f.Runs, f.Work, q, "anonymous")
	for _, b := range a.members {
		if bytes.Contains(b, []byte(marker)) {
			t.Fatal("restricted comment")
		}
	}
	var run struct {
		N        int
		Keys     []string
		Estimate float64
	}
	t04.Must(t, json.Unmarshal(a.members["runs/run-1.json"], &run))
	if run.N != 96 || len(run.Keys) != 96 || !slices.Contains(run.Keys, "unit-1") {
		t.Fatal("safe sample suppressed")
	}
	t04.Near(t, run.Estimate, f.Oracle.Cells["base-A"].Estimate)
	q.Settings.SampleKeys = true
	q.Settings.ProductNames = true
	docs, e := ShareProjection(f.Runs, f.Work, q)
	t04.Must(t, e)
	t04.Must(t, json.Unmarshal(docs["runs/run-1.json"], &run))
	if !slices.Contains(run.Keys, "a01-2025-06") {
		t.Fatal("unrestricted key missing")
	}
	q.Question = marker
	_, e = Preview(f.Runs, f.Work, q)
	verifyErr(t, e, Restricted, "question")
	q.Question = "0"
	_, e = Preview(f.Runs, f.Work, q)
	t04.Must(t, e)
	q.Settings.SmallCellK = 4
	_, e = Preview(f.Runs, f.Work, q)
	verifyErr(t, e, Invalid, "settings")
}

func TestSmallCell(t *testing.T) {
	t.Parallel()
	if !small([]byte(`{"steps":[{"exits":{"months":{"partial":[{"count":1}],"whole":[{"count":12}]}}}]}`), 5) {
		t.Fatal("June 1 not detected")
	}
	if small([]byte(`{"count":5,"estimate":1}`), 5) {
		t.Fatal("threshold inclusive")
	}
	doc := projectTable([]byte(`{"cells":[{"cell":"A","n":96,"estimate":1,"ci":[0,2]}],"steps":[{"delta":0}]}`), true)
	raw := t04.JSON(t, doc)
	assertSuppressed(t, raw)
	if !bytes.Contains(raw, []byte(`"estimate":1`)) || !bytes.Contains(raw, []byte(`"delta":0`)) {
		t.Fatal("lost legitimate values")
	}
}

func TestSanitizedError(t *testing.T) {
	t.Parallel()
	if _, e := Open("absent", t.TempDir()); e == nil || os.IsNotExist(e) {
		t.Fatal("unsanitized path error")
	}
}

// A sweep makes many previews for one request, so their jobs carry the digest
// of the owner record. The run needs them also when the job file is lost.
func TestSweepPreview(t *testing.T) {
	c := newCatalog(Study{"t04", true})
	const owner = `{"key":"u1","proposal":"prop-a","request_id":"scan","sweep":"sweep-a"}`
	for p, b := range map[string]string{
		"runs/r1/run.json":                                 `{"derivation":{"base_run":"r0","proposal":"prop-a","authorization":"auth-a","request_id":"go","preview":{"version":2}}}`,
		"workspace/proposals/prop-a/proposal.json":         `{"schema":"ariadne.proposal/v1","judgment":{"id":"judg-a"},"selection":{"id":"sel-a"},"parents":["prop-b"]}`,
		"workspace/proposals/prop-a/previews/2/owner.json": `{"request_id":"scan","proposal":"prop-a","sweep":"sweep-a","key":"u1"}`,
		"workspace/proposals/prop-a/previews/1/owner.json": `{"request_id":"other","proposal":"prop-a"}`,
	} {
		c.files[p] = classify(p, []byte(b))
	}
	on := c.depends("r1")
	request := "preview-" + t04.SHA([]byte(owner))[:32]
	for _, r := range []ref{{"run", "r0"}, {"auth", "auth-a"}, {"job", jobs.ID("go")}, {"job", jobs.ID(request)}, {"request", request}, {"sweep", "sweep-a"}, {"index", "workspace/http-requests/sweep/scan.json"}, {"judgment", "judg-a"}, {"selection", "sel-a"}, {"proposal", "prop-b"}} {
		if !on[r] {
			t.Fatal("not followed", r, on)
		}
	}
	if on[ref{"job", jobs.ID("other")}] || on[ref{"job", jobs.ID("scan")}] {
		t.Fatal(on)
	}
}
