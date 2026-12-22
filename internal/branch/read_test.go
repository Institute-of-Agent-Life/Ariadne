package branch

import (
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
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
			})
		})
	}
}
