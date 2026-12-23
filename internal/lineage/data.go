package lineage

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
)

// DataRun is what a run says about its sample: the declaration, the units, the
// members and the records. The run may have no coefficient, or may have failed
// with its evidence intact. It is another type than Run, so that nothing which
// needs an estimate accepts it.
type DataRun struct{ run *Run }

// NoEstimate says that a run gives no coefficient to rely on. Only such a run may
// lack more of what is extracted with it.
func NoEstimate(v *baseline.VerifiedRun) bool {
	return v.Record.Status == "failed" || v.Estimate.Reason != "" || v.SE.Reason != ""
}

// OpenData reads the sample of a run from the archive that the caller verified
// and holds open, so that all evidence is from the same one. It reads no estimate.
func OpenData(v *baseline.VerifiedRun) (*DataRun, error) {
	r := &Run{ID: v.Record.RunID}
	if err := r.load(v, true); err != nil {
		return nil, err
	}
	q := r.Eligibility
	for _, c := range []Check{q.Run.Check, q.Extract, q.Lineage} {
		if !c.OK {
			reason := "前置核验未通过"
			if c.Reason != nil {
				reason = *c.Reason
			}
			return nil, fmt.Errorf("%w：%s", ErrIneligible, reason)
		}
	}
	return &DataRun{r}, nil
}

func (d *DataRun) Declaration() *Declaration         { return d.run.Declaration }
func (d *DataRun) Unit(id string) (*Unit, error)     { return d.run.Unit(id) }
func (d *DataRun) Record(id string) (*Record, error) { return d.run.Record(id) }

// unitChecks compare the unit table with itself, with the sample and with the sums
// of its members. The panel can come from another source than the members.
var unitChecks = []string{"in_sample", "numerator", "denominator", "status", "value"}

// MemberConflicts lists where the members contradict their rule, their records or
// each other, over all units in order. They do not refuse the run here.
func (d *DataRun) MemberConflicts() []Conflict {
	out := []Conflict{}
	for _, id := range slices.Sorted(maps.Keys(d.run.states)) {
		for _, c := range d.run.states[id].conflicts {
			if !slices.Contains(unitChecks, c.Check) {
				out = append(out, c)
			}
		}
	}
	return out
}

var ErrNoTable = errors.New("缺少可核对的来源表")

// Entry is one original record with what became of it.
type Entry struct {
	Key, Unit string
	Membership
}

// Entries lists every original record in its order. A record without a member,
// or a member without a record, is an error: the list would not be complete.
func (d *DataRun) Entries() ([]Entry, error) {
	r := d.run
	for _, t := range []*table{r.records, r.members} {
		if t.issue != nil {
			return nil, fmt.Errorf("%w：%s", ErrNoTable, t.issue.detail)
		}
	}
	out := []Entry{}
	for _, key := range r.records.keys {
		x, err := r.Record(key)
		if err != nil {
			return nil, err
		}
		if x.Membership == nil {
			return nil, fmt.Errorf("%w：记录 %s 没有对应成员", ErrNoTable, key)
		}
		out = append(out, Entry{key, r.records.rows[key]["unit"], *x.Membership})
	}
	if len(r.members.keys) != len(out) {
		return nil, fmt.Errorf("%w：有成员找不到原始记录", ErrNoTable)
	}
	return out, nil
}

// Units lists the units of the panel in its order.
func (d *DataRun) Units() ([]string, error) {
	if p := d.run.units.issue; p != nil {
		return nil, fmt.Errorf("%w：%s", ErrNoTable, p.detail)
	}
	return d.run.units.keys, nil
}
