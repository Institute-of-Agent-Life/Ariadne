package jobs

import (
	"errors"
	"slices"
	"testing"
)

// The last check comes after the reservation and before the debit. A refusal
// gives the reservation back, and a check that passes changes nothing.
func TestClear(t *testing.T) {
	for _, refused := range []error{nil, ErrUnverified} {
		s := setup(t)
		var did []string
		step := func(name string, e error) func(*Job) error {
			return func(j *Job) error {
				if name == "clear" && (j.Exec != "registered" || j.CostState != "reserved") {
					t.Error(j.Exec, j.CostState)
				}
				did = append(did, name)
				return e
			}
		}
		s.Reserve, s.Release, s.Debit, s.Clear = step("reserve", nil), step("release", nil), step("debit", nil), step("clear", refused)
		b := Binding{Kind: "run", TaskID: "task", RequestID: "last", StepKey: "last", OriginStep: "last"}
		s.Fault = func(stage string) error {
			if stage == "issued" {
				return ErrConflict
			}
			return nil
		}
		_, e := s.Dispatch(b)
		want := []string{"reserve", "clear", "debit"}
		if refused != nil {
			want = []string{"reserve", "clear", "release"}
			if j, e := s.Get(ID("last")); e != nil || j.Outcome != "blocked" || j.Exec != "exited" {
				t.Error(j, e)
			}
		}
		if e == nil || refused != nil && !errors.Is(e, refused) || !slices.Equal(did, want) {
			t.Error(did, e)
		}
	}
}
