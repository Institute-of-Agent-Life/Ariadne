package lineage

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

// The sample of a run can be explained without its coefficient, as long as the
// evidence is whole. Open refuses the same runs as before.
func TestOpenData(t *testing.T) {
	for mode, want := range map[string]struct{ open, data bool }{
		"": {true, true}, "bad_se": {false, true}, "failed": {false, true}, "timeout": {false, false}, "changed": {false, false}, "no_sample": {false, false},
	} {
		t.Run(mode, func(t *testing.T) {
			e := standard()
			e.mode = mode
			dir := e.run(t)
			if got := Open(dir).Eligibility.OK(); got != want.open {
				t.Fatal("Open", got)
			}
			v, err := baseline.OpenVerified(dir)
			check(t, err)
			defer v.Close()
			d, err := OpenData(v)
			if (err == nil) != want.data {
				t.Fatal("OpenData", err)
			}
			if err != nil {
				if !errors.Is(err, ErrIneligible) {
					t.Fatal(err)
				}
				return
			}
			u, err := d.Unit("A")
			check(t, err)
			units, err := d.Units()
			check(t, err)
			entries, err := d.Entries()
			check(t, err)
			if u.Status != "verified" || len(units) == 0 || units[0] != "A" || d.Declaration() == nil || len(entries) == 0 {
				t.Fatal(u, units, entries)
			}
			for _, x := range entries {
				r, err := d.Record(x.Key)
				check(t, err)
				if x.Unit == "" || x.Kept != r.Membership.Kept || x.ReasonCode == "" {
					t.Fatalf("%+v", x)
				}
			}
		})
	}
}

// A list that is not complete is an error, not a shorter list.
func TestEntriesAreComplete(t *testing.T) {
	for name, change := range map[string]func(*example){
		"member without record": func(e *example) { e.members += "lost,A,0,duplicate_text,重复,0,1,A/g01,r1,text,v1,L\n" },
		"record without member": func(e *example) { e.members = strings.Replace(e.members, second, "", 1) },
		"no record table":       func(e *example) { e.omit(t, "record") },
	} {
		e := standard()
		change(&e)
		v, err := baseline.OpenVerified(e.run(t))
		check(t, err)
		defer v.Close()
		d, err := OpenData(v)
		check(t, err)
		if list, err := d.Entries(); err == nil {
			t.Fatal(name, list)
		}
	}
}

// What is wrong with the members is told apart from a unit table that does not
// agree with them, which can come from another source.
func TestMemberConflicts(t *testing.T) {
	kept := func(e *example) {
		e.members = strings.Replace(e.members, second, "r2,A,1,kept,保留,1,1,A/g01,r1,text,v1,L\n", 1)
	}
	for name, c := range map[string]struct {
		change func(*example)
		all    int
		want   []string
	}{
		"right": {func(*example) {}, 0, []string{}},
		"panel": {func(e *example) { e.units = strings.Replace(e.units, "50,1,2,", "50,2,4,", 1) }, 2, []string{}},
		"kept":  {kept, 4, []string{"kept", "reason_code"}},
	} {
		e := standard()
		c.change(&e)
		v, err := baseline.OpenVerified(e.run(t))
		check(t, err)
		defer v.Close()
		d, err := OpenData(v)
		check(t, err)
		u, err := d.Unit("A")
		check(t, err)
		got := []string{}
		for _, x := range d.MemberConflicts() {
			got = append(got, x.Check)
		}
		if len(u.Conflicts) != c.all || !slices.Equal(got, c.want) {
			t.Fatal(name, u.Conflicts, got)
		}
	}
}

// A table is refused for the same reason before a run is archived and after. The
// answer given before says where, but never what a cell holds.
func TestCheckTable(t *testing.T) {
	for name, tc := range map[string]struct {
		level, old, new, column, secret string
		row                             int
	}{
		"good":        {"unit", "", "", "", "", 0},
		"sample flag": {"unit", "computable,1\nB", "computable,yes\nB", "in_sample", "yes", 1},
		"status":      {"unit", "1,1,computable", "1,1,perhaps", "status", "perhaps", 2},
		"number":      {"unit", ",1,2,", ",1,many,", "denominator", "many", 1},
		"value":       {"unit", ",50,", ",half,", "x", "half", 1},
		"kept":        {"membership", "r1,A,1", "r1,A,maybe", "kept", "maybe", 2},
		"weight":      {"membership", "保留,1,1,A", "保留,heavy,1,A", "weight", "heavy", 2},
		"rule":        {"membership", "c,text", "c,unheard", "rule", "unheard", 5},
		"no unit":     {"membership", "b,B,", "b,,", "unit", "", 4},
		"order":       {"record", ",u,1,", ",u,early,", "seq", "early", 3},
		"key twice":   {"record", "c,C,别的", "b,C,别的", "comment_id", "别的", 5},
		"no column":   {"record", "account", "owner", "", "", 0},
		"torn":        {"record", "b,B,", "b,B,\"", "", "另一个", 0},
	} {
		t.Run(name, func(t *testing.T) {
			e := standard()
			raw := map[string]*string{"unit": &e.units, "membership": &e.members, "record": &e.records}[tc.level]
			if tc.old != "" && strings.Count(*raw, tc.old) != 1 {
				t.Fatal("fixture mismatch")
			}
			*raw = strings.Replace(*raw, tc.old, tc.new, 1)
			r := open(t, e)
			got := map[string]*table{"unit": r.units, "membership": r.members, "record": r.records}[tc.level]
			err := CheckTable([]byte(*raw), tc.level, r.Declaration.Levels[tc.level], r.Declaration.Rules)
			if name == "good" {
				if err != nil || got.issue != nil {
					t.Fatal(err, got.issue)
				}
				return
			}
			var p *TableError
			if !errors.As(err, &p) || got.issue == nil || !strings.HasPrefix(got.issue.detail, p.Reason) {
				t.Fatal(err, got.issue)
			}
			if p.File != r.Declaration.Levels[tc.level].File || p.Column != tc.column || p.Row != tc.row || !strings.Contains(err.Error(), p.File) || !strings.Contains(err.Error(), tc.column) {
				t.Fatalf("%+v", p)
			}
			if tc.secret != "" && strings.Contains(err.Error(), tc.secret) {
				t.Fatal("quotes a cell", err)
			}
		})
	}
}
