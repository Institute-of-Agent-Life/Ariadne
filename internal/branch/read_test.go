package branch

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func smallSweep(t *testing.T) *fixture {
	return setup(t, "t01", "base", func(src string) {
		units := strings.Fields(string(read(t, filepath.Join(src, "t01/reference/base/sample.csv"))))
		var args []string
		for _, u := range units[3:] {
			args = append(args, "--restore", u)
		}
		addArgs(t, src, args...)
	})
}
func unchangedRead(t *testing.T, f *fixture, fn func()) {
	t.Helper()
	snapshot := func() map[string]string {
		m := map[string]string{}
		for _, root := range []string{f.runs, f.work} {
			must(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
				if e != nil {
					return e
				}
				i, e := d.Info()
				if e != nil {
					return e
				}
				m[p] = i.ModTime().String()
				if i.Mode().IsRegular() {
					m[p] += sum(read(t, p))
				}
				return nil
			}))
		}
		return m
	}
	before := snapshot()
	for range 2 {
		fn()
		if !reflect.DeepEqual(before, snapshot()) {
			t.Fatal("read changed a file or timestamp")
		}
	}
}
func TestReadOnlyBranch(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "restore-one", nil)
	unchangedRead(t, f, func() {
		v, e := f.Levers(f.base)
		must(t, e)
		if v.Base.Run != f.base || v.Current["dedupe"] != "text" || !reflect.DeepEqual(v.Current["restore"], []string{focus}) || v.Declaration.Schema != "ariadne.levers/v1" {
			t.Fatal(v)
		}
	})
	unchangedRead(t, f, func() {
		r, e := f.Refusals()
		must(t, e)
		if len(r) != 0 {
			t.Fatal(r)
		}
	})
	p := f.propose(t, input(f.base, "batch", "", Change{Lever: "dedupe", Old: "text", New: "all"}))
	req := f.authorize(t, p)
	res := f.execute(t, req, 0)
	req.RequestID = "spent"
	_, e := f.Run(req)
	if !errors.Is(e, ErrUnauthorized) {
		t.Fatal(e)
	}
	unchangedRead(t, f, func() {
		r, e := f.Refusals()
		must(t, e)
		if len(r) != 1 || r[0].RequestID != "spent" || r[0].Proposal != p.ID {
			t.Fatal(r)
		}
	})
	unchangedRead(t, f, func() {
		s, e := f.ProposalStatus(p.ID)
		must(t, e)
		if s.Proposal.ID != p.ID || !slices.Equal(s.Previews, []int{1}) || len(s.Authorizations) != 1 {
			t.Fatal(s)
		}
		a := s.Authorizations[0]
		if a.ID != req.Authorization || a.Version != 1 || a.Used != 1 || a.Limit != 1 || len(a.Runs) != 1 || *a.Runs[0].Result != *res {
			t.Fatal(a)
		}
	})
	g := smallSweep(t)
	s, e := g.CreateSweep(g.base, "restore", "unit")
	must(t, e)
	unchangedRead(t, g, func() {
		v, e := g.LatestSweep(s.ID)
		must(t, e)
		if v.Summary != nil {
			t.Fatal(v)
		}
	})
	a, e := g.Authorize("test", "", []Item{{Sweep: s.ID}}, 1)
	must(t, e)
	for range 10 {
		_, e = g.Summary(s.ID, a.ID)
		must(t, e)
	}
	v, e := g.RunSweep(s.ID, a.ID, "go")
	must(t, e)
	unchangedRead(t, g, func() {
		got, e := g.LatestSweep(s.ID)
		must(t, e)
		if got.Sweep.ID != s.ID || got.Summary == nil || got.Summary.SummarySHA256 != v.SummarySHA256 || got.Summary.Version != 11 {
			t.Fatal(got)
		}
	})
	unchangedRead(t, g, func() {
		status, e := g.ProposalStatus(s.Entries[0].Proposal)
		must(t, e)
		if len(status.Authorizations) != 1 || status.Authorizations[0].Used != 1 {
			t.Fatal(status)
		}
	})
}
func TestReadOnlyInterrupted(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	for _, stage := range []string{"registered", "reserved-durable", "reserved", "published"} {
		t.Run(stage, func(t *testing.T) {
			req := f.independent(t, stage)
			f.interrupt = stopAt(stage)
			_, e := f.Run(req)
			if !errors.Is(e, errStopped) {
				t.Fatal(e)
			}
			f.reopen(t)
			unchangedRead(t, f, func() {
				s, e := f.ProposalStatus(req.Proposal)
				must(t, e)
				want := 1
				if stage == "registered" {
					want = 0
				}
				if len(s.Authorizations) != 1 || s.Authorizations[0].Used != want {
					t.Fatal(s)
				}
				all, e := f.Quotas()
				must(t, e)
				i := slices.IndexFunc(all, func(q Quota) bool { return q.Authorization == req.Authorization })
				runs := 0
				for _, r := range s.Authorizations[0].Runs {
					if r.Result != nil {
						runs++
					}
				}
				if q := all[i]; q.Err != nil || q.Used != want || q.Limit != 1 || q.Proposal != req.Proposal || len(q.Runs) != runs {
					t.Fatalf("%+v", q)
				}
			})
		})
	}
}

// Each authorization is counted for itself. What does not hold together leaves the
// others as they were, and is never counted as nothing.
func TestReadOnlyQuotas(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	reqs := []Request{f.independent(t, "one"), f.independent(t, "two")}
	slices.SortFunc(reqs, func(a, b Request) int { return strings.Compare(a.Authorization, b.Authorization) })
	runs := []Result{}
	for _, req := range reqs {
		runs = append(runs, *f.execute(t, req, 0))
	}
	use := func(i int) string {
		return filepath.Join(f.work, "authorizations", reqs[i].Authorization, "uses/0", reqs[i].RequestID+".json")
	}
	check := func(when string, used ...int) {
		t.Helper()
		all, e := f.Quotas()
		must(t, e)
		if len(all) != 2 {
			t.Fatal(when, all)
		}
		for i, q := range all {
			if q.Authorization != reqs[i].Authorization || q.Index != 0 || q.Limit != 1 {
				t.Errorf("%s: %+v", when, q)
			}
			if used[i] < 0 {
				if q.Err == nil {
					t.Errorf("%s: %d is counted: %+v", when, i, q)
				}
			} else if q.Err != nil || q.Used != used[i] || len(q.Runs) != 1 || !q.Runs[0].same(runs[i]) {
				t.Errorf("%s: %d: %+v", when, i, q)
			}
		}
	}
	check("used", 1, 1)

	name := use(0)
	whole := read(t, name)
	var r Reservation
	must(t, json.Unmarshal(whole, &r))
	junk := filepath.Join(filepath.Dir(name), "x.json")
	must(t, os.WriteFile(junk, []byte("{}"), 0600))
	check("a use that says nothing", -1, 1)
	must(t, os.Remove(junk))
	other := r
	other.Result = new(Result)
	*other.Result = *r.Result
	other.Result.Run = runs[1].Run
	must(t, os.WriteFile(name, encode(other), 0600))
	check("the result of another run", -1, 1)
	other.Result.Run, other.Result.RunSHA256 = r.Result.Run, runs[1].RunSHA256
	must(t, os.WriteFile(name, encode(other), 0600))
	check("the digest of another run", -1, 1)
	must(t, os.WriteFile(name, whole, 0600))
	receipt := filepath.Join(f.work, "jobs", jobs.ID(r.RequestID), "receipt.json")
	kept := read(t, receipt)
	must(t, os.Remove(receipt))
	check("no receipt of the work", -1, 1)
	must(t, os.WriteFile(receipt, kept, 0600))
	// It was cut short between the work and the record of the use.
	must(t, os.WriteFile(name, encode(Reservation{Binding: r.Binding}), 0600))
	check("only the job has the result", 1, 1)
	must(t, os.WriteFile(name, whole, 0600))
	// The second one says that the request of the first was made with it.
	other = r
	other.Authorization = reqs[1].Authorization
	wrong := filepath.Join(filepath.Dir(use(1)), r.RequestID+".json")
	must(t, os.WriteFile(wrong, encode(other), 0600))
	check("one request with two authorizations", -1, -1)
	must(t, os.Remove(wrong))

	b := r.Binding
	b.RequestID = "held"
	args := encode(b)
	j := jobs.Job{ID: jobs.ID("held"), Schema: "ariadne.job/v1", Exec: "registered", Runs: "run-held",
		Binding: jobs.Binding{RequestID: "held", Kind: "run", Proposal: b.Proposal, ContentSHA256: b.ContentSHA256, Executor: policy.Local(), Args: args}}
	must(t, os.MkdirAll(filepath.Join(f.work, "jobs/conflicts"), 0700))
	held := filepath.Join(f.work, "jobs/conflicts", jobs.ID("held")+".json")
	must(t, os.WriteFile(held, encode(j), 0600))
	check("a contradicted registration holds a place", 2, 1)
	must(t, os.WriteFile(held, []byte("{}"), 0600))
	if all, e := f.Quotas(); e == nil {
		t.Error("nobody knows whose place that is:", all)
	}
	must(t, os.Remove(held))
	check("as before", 1, 1)
}
