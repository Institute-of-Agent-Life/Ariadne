package egress

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// The label of one record differs, so whoever knows the base of the same study
// could tell which record it is.
const label, changedLabel = "，想要自己选。,1,t01/v1", "，想要自己选。,0,t01/v1"

// twin opens a run of the real study that has the id of the synthetic one.
func twin(t *testing.T, c *Catalog) *Catalog {
	t.Helper()
	tmp := filepath.Dir(c.runs)
	dir := tmp + "/src/t01/"
	old, e := os.ReadFile(dir + "base.lineage.json")
	must(t, e)
	raw, e := os.ReadFile(dir + "base.manifest.json")
	must(t, e)
	next := bytes.Replace(old, []byte(`"synthetic": true`), []byte(`"synthetic": false`), 1)
	raw = bytes.Replace(raw, []byte(`"synthetic": true`), []byte(`"synthetic": false`), 1)
	raw = bytes.ReplaceAll(raw, []byte(hash(old)), []byte(hash(next)))
	must(t, os.WriteFile(dir+"base.lineage.json", next, 0600))
	must(t, os.WriteFile(dir+"base.manifest.json", raw, 0600))
	return another(t, c)
}

// another opens a run with the changed label.
func another(t *testing.T, c *Catalog) *Catalog {
	t.Helper()
	x, e := Open(c.runs, archiveRun(t, filepath.Dir(c.runs), "comments", label, changedLabel), fields)
	must(t, e)
	return x
}

// earlier removes what a delivery says about the kind of its study.
func earlier(t *testing.T, s *jobs.Store, id string) {
	t.Helper()
	said := []byte(`,"synthetic":true`)
	strip := func(name string) []byte {
		raw := read(t, s, name)
		if !bytes.Contains(raw, said) {
			t.Fatal(name, "does not say whether its study is synthetic")
		}
		return bytes.Replace(raw, said, nil, 1)
	}
	must(t, s.Root.WriteFile(requestPath(id), strip(requestPath(id)), 0600))
	raw := read(t, s, receipt(id))
	var r Record
	must(t, json.Unmarshal(raw, &r))
	raw = strip(receipt(id))
	if r.LedgerSHA256 != "" {
		book := read(t, s, ledger(r.Recipient))
		for line := range bytes.Lines(book) {
			if line = bytes.TrimSuffix(line, []byte("\n")); hash(line) == r.LedgerSHA256 {
				old := bytes.Replace(line, said, nil, 1)
				must(t, s.Root.WriteFile(ledger(r.Recipient), bytes.Replace(book, line, old, 1), 0600))
				raw = bytes.Replace(raw, []byte(r.LedgerSHA256), []byte(hash(old)), 1)
			}
		}
	}
	must(t, s.Root.WriteFile(receipt(id), raw, 0600))
}

// A synthetic study and a real one can have the same id. Neither delivers, counts
// or cites what belongs to the other one.
func TestTwinStudies(t *testing.T) {
	c := fixture(t)
	real := twin(t, c)
	s := workspace(t)
	theirs, unsaid := summary, summary
	theirs.Synthetic, unsaid.Synthetic = jobs.Real, jobs.Unsaid
	units := []string{"01-2025-03"}
	denied := func(id string, e error) {
		t.Helper()
		if !errors.Is(e, ErrRestricted) {
			t.Error(id, e)
		}
		if _, e := s.Root.Stat("egress/" + id); !os.IsNotExist(e) {
			t.Error(id, "was stored")
		}
	}
	for name, x := range map[string]struct {
		c *Catalog
		a Access
	}{"real": {c, theirs}, "synthetic": {real, summary}, "unsaid": {c, unsaid}, "unsaid-real": {real, unsaid}} {
		_, e := x.c.Publish(s, "publish-"+name, x.a, Report{Run: x.c.run.ID, Units: units})
		denied("publish-"+name, e)
		_, e = x.c.Stage(s, "stage-"+name, x.a, []Reference{template})
		denied("stage-"+name, e)
		if e = x.c.Check(s, x.a, []byte("可以")); !errors.Is(e, ErrRestricted) || errors.Is(e, jobs.ErrUnverified) != (x.a == unsaid) {
			t.Error(name, e)
		}
	}
	must(t, c.Check(s, summary, []byte("可以")))
	// The policy of the synthetic study lets nothing of the real one leave.
	if e := real.Check(s, theirs, []byte("可以")); !errors.Is(e, ErrRestricted) {
		t.Error("before it has a policy", e)
	}
	p, e := policy.Current(s, summary.owner())
	must(t, e)
	p.Synthetic = jobs.Real
	must(t, policy.Publish(s, p, true, 0))
	must(t, real.Check(s, theirs, []byte("可以")))
	if e := real.Check(s, unsaid, []byte("可以")); !errors.Is(e, jobs.ErrUnverified) {
		t.Error("terms without the kind passed as those of the real study", e)
	}

	publish(t, c, s, "ours", summary, Report{Run: c.run.ID, Units: units})
	if b := publish(t, real, s, "theirs", theirs, Report{Run: real.run.ID, Units: units}); !strings.Contains(b, `"numerator":0`) || strings.Contains(b, "抑制") {
		t.Error("the history of the synthetic study counted", b)
	}
	for name, r := range map[string]Report{"run": {Run: real.run.ID, Units: units}, "compare": {Run: c.run.ID, Compare: real.run.ID, Units: units}} {
		_, e := c.Publish(s, "report-"+name, summary, r)
		denied("report-"+name, e)
	}

	must(t, s.Locked(func() error {
		return s.Task(jobs.Task{ID: "task", Study: "t01", Synthetic: jobs.Real, Channel: "fake", By: "tester"})
	}))
	published := Reference{Kind: "published", ID: "theirs"}
	var pub Record
	must(t, json.Unmarshal(read(t, s, receipt("theirs")), &pub))
	reply := makeReply(t, s, "turn", "task", pub, nil)
	for name, ref := range map[string]Reference{"published": published, "input": inputRef(t, s, "task", "核對單位"), "reply": reply, "status": {Kind: "status", ID: reply.ID}} {
		_, e := c.Stage(s, "cited-"+name, summary, []Reference{ref})
		denied("cited-"+name, e)
		if _, e = real.Stage(s, "own-"+name, theirs, []Reference{ref}); e != nil {
			t.Error("own", name, e)
		}
	}

	// A receipt and its request that were moved to the other study do not agree
	// with the line of the ledger.
	for _, name := range []string{receipt("ours"), requestPath("ours")} {
		raw := bytes.Replace(read(t, s, name), []byte(`"synthetic":true`), []byte(`"synthetic":false`), 1)
		must(t, s.Root.WriteFile(name, raw, 0600))
	}
	if _, e := real.Stage(s, "moved", theirs, []Reference{template}); !errors.Is(e, ErrRestricted) || !strings.Contains(e.Error(), ledger(summary.Recipient)) {
		t.Error("moved", e)
	}
}

// A use of a grant counts in its own study, also if both name a grant alike.
func TestTwinExcerpts(t *testing.T) {
	c := fixture(t)
	real := twin(t, c)
	s := workspace(t)
	p, e := policy.Current(s, summary.owner())
	must(t, e)
	p.Synthetic = jobs.Real
	must(t, policy.Publish(s, p, true, 0))
	for _, x := range []struct {
		id   string
		c    *Catalog
		kind jobs.StudyKind
	}{{"ours", c, jobs.Synthetic}, {"theirs", real, jobs.Real}} {
		a := selectText(t, s, x.c, pick{"c00001", 2, 4})
		a.Synthetic = x.kind
		grant(t, s, x.c, a, 1)
		_, e = send(x.c, s, x.id, a, false)
		must(t, e)
		if _, e = send(x.c, s, x.id+"-more", a, false); !errors.Is(e, ErrRestricted) {
			t.Error(x.id, "over the limit", e)
		}
	}
}

// Deliveries from before did not say which of the two studies they belong to.
func TestEarlierDeliveries(t *testing.T) {
	c := fixture(t)
	next := another(t, c)
	s := workspace(t)
	report := Report{Run: next.run.ID, Units: []string{"01-2025-03"}}
	// One about other records comes first. It is never the reason.
	publish(t, c, s, "aside", summary, Report{Run: c.run.ID, Units: []string{"02-2025-03"}})
	earlier(t, s, "aside")
	old, e := c.Publish(s, "old", summary, Report{Run: c.run.ID, Units: report.Units})
	must(t, e)
	earlier(t, s, "old")
	unclear := func(id string, e error) {
		t.Helper()
		if !errors.Is(e, ErrRestricted) || !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), receipt("old")) {
			t.Error(id, e)
		}
		if _, e := s.Root.Stat(receipt(id)); !os.IsNotExist(e) {
			t.Error(id, "was decided")
		}
	}
	cite := []Reference{{Kind: "published", ID: "old"}}

	// The run that it was made from says the kind.
	again, e := c.Publish(s, "old", summary, Report{Run: c.run.ID, Units: report.Units})
	if e != nil || again.SHA256 != old.SHA256 {
		t.Error("the delivery cannot be repeated", e)
	}
	_, e = c.Stage(s, "same-run", summary, cite)
	must(t, e)

	// For another run nobody can tell.
	_, e = next.Publish(s, "new", summary, report)
	unclear("new", e)
	_, e = next.Stage(s, "cites", summary, cite)
	unclear("cites", e)
	_, e = next.Stage(s, "alone", summary, []Reference{template})
	must(t, e)
	if b := publish(t, next, s, "elsewhere", other, report); !strings.Contains(b, `"numerator":0`) {
		t.Error("another recipient", b)
	}

	var rec Record
	must(t, json.Unmarshal(read(t, s, receipt("old")), &rec))
	if a, b := c.Settle(s.Root, rec), next.Settle(s.Root, rec); a.Synthetic != jobs.Synthetic || b.Synthetic != jobs.Unsaid {
		t.Error("settled by another run", a.Synthetic, b.Synthetic)
	}

	// It shares no record with another unit, so there it does not matter.
	apart := Report{Run: next.run.ID, Units: []string{"08-2025-05"}}
	if b := publish(t, next, s, "apart", summary, apart); !strings.Contains(b, `"numerator"`) || strings.Contains(b, "抑制") {
		t.Error("held up by a delivery about other records", b)
	}
	_, e = next.Publish(s, "mixed", summary, Report{Run: next.run.ID, Units: append(apart.Units, report.Units...)})
	unclear("mixed", e)

	// The researcher completes the receipt, and the same requests pass.
	raw := read(t, s, receipt("old"))
	must(t, s.Root.WriteFile(receipt("old"), bytes.Replace(raw, []byte(`"study":"t01"`), []byte(`"study":"t01","synthetic":true`), 1), 0600))
	if b := publish(t, next, s, "new", summary, report); !strings.Contains(b, "抑制：會辨識 1 條記錄") {
		t.Error("the history does not count", b)
	}
	_, e = next.Stage(s, "cites", summary, cite)
	must(t, e)
}

// A delivery that was interrupted before its receipt goes on.
func TestEarlierRequest(t *testing.T) {
	c := fixture(t)
	next := another(t, c)
	s := workspace(t)
	_, e := send(c, s, "old", summary, false)
	must(t, e)
	earlier(t, s, "old")
	must(t, s.Root.Remove(receipt("old")))
	r, e := send(c, s, "old", summary, false)
	must(t, e)
	if r.Synthetic != jobs.Synthetic {
		t.Error("the receipt does not say the kind")
	}
	_, e = next.Stage(s, "next", summary, []Reference{template})
	must(t, e)
}

// An excerpt may be delivered a limited number of times under one grant.
func TestEarlierExcerpts(t *testing.T) {
	c := fixture(t)
	next := another(t, c)
	s := workspace(t)
	a := selectText(t, s, c, pick{"c00001", 2, 4})
	b := selectText(t, s, next, pick{"c00001", 2, 4})
	grant(t, s, c, a, 1)
	_, e := send(c, s, "old", a, false)
	must(t, e)
	earlier(t, s, "old")
	grant(t, s, next, b, 1)
	if _, e = send(next, s, "one", b, false); !errors.Is(e, jobs.ErrUnverified) || !strings.Contains(e.Error(), receipt("old")) {
		t.Error(e)
	}
	grant(t, s, next, b, 2)
	_, e = send(next, s, "one", b, false)
	must(t, e)
	if _, e = send(next, s, "two", b, false); !errors.Is(e, ErrRestricted) {
		t.Error("over the limit", e)
	}
}

// A selection that does not say whether its study is synthetic is none of the real
// study either.
func TestSelectionWithoutKind(t *testing.T) {
	c := fixture(t)
	for kind, c := range map[string]*Catalog{"true": c, "false": twin(t, c)} {
		s := workspace(t)
		a := selectText(t, s, c, pick{"c00001", 2, 4})
		name := "selections/" + a.Selection + "/selection.json"
		whole, said := read(t, s, name), []byte(`"synthetic":`+kind+`,`)
		if bytes.Count(whole, said) != 1 {
			t.Fatal(string(whole))
		}
		_, e := c.selection(s, a.Selection)
		must(t, e)
		for _, other := range []string{"", `"synthetic":null,`} {
			must(t, s.Root.WriteFile(name, bytes.Replace(whole, said, []byte(other), 1), 0600))
			if sel, e := c.selection(s, a.Selection); !errors.Is(e, ErrRestricted) || sel.text != nil {
				t.Errorf("%s with %q: %v", kind, other, e)
			}
		}
	}
}
