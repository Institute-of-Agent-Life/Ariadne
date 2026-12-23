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
