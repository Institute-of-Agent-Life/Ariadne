package jobs

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// StudyKind tells a synthetic study from a real one with the same id. The zero
// value is not an answer: tasks from before the kind was recorded lack it, and
// they are not taken for work on a real study.
type StudyKind uint8

const (
	Unsaid StudyKind = iota
	Real
	Synthetic
)

func KindOf(synthetic bool) StudyKind {
	if synthetic {
		return Synthetic
	}
	return Real
}

func (k StudyKind) MarshalJSON() ([]byte, error) {
	if k == Unsaid {
		return []byte("null"), nil
	}
	return strconv.AppendBool(nil, k == Synthetic), nil
}

func (k *StudyKind) UnmarshalJSON(raw []byte) error {
	synthetic := string(raw) == "true"
	if !synthetic && string(raw) != "false" {
		return errors.New("synthetic")
	}
	*k = KindOf(synthetic)
	return nil
}

// UnsaidError names a record of a study that does not say whether it is
// synthetic. Both names are Ariadne's own, so the researcher may read them.
type UnsaidError struct{ Record, Study string }

func (e *UnsaidError) Error() string {
	return fmt.Sprintf("%v：%s 没有写明研究 %s 是真实还是合成（synthetic）", ErrUnverified, e.Record, e.Study)
}
func (e *UnsaidError) Unwrap() error { return ErrUnverified }

// Owner is the study that a record names. Without the kind that can be either of
// two studies.
func Owner(record, study string, kind StudyKind) (refs.Study, error) {
	if study != "" && kind == Unsaid {
		return refs.Study{}, &UnsaidError{record, study}
	}
	return refs.Study{ID: study, Synthetic: kind == Synthetic}, nil
}

// Owner is the study of a task, if the task names one.
func (t Task) Owner() (refs.Study, error) { return Owner("任务 "+t.ID, t.Study, t.Synthetic) }

// Identified returns ErrUnverified for a task that names a study without its kind.
func (t Task) Identified() error { _, e := t.Owner(); return e }

// SameStudy compares the whole identity. If the ids agree and one of the two
// does not say its kind, nobody can tell, and the error names that task.
func (t Task) SameStudy(o Task) (bool, error) {
	if t.Study != o.Study {
		return false, nil
	}
	if e := errors.Join(t.Identified(), o.Identified()); e != nil {
		return false, e
	}
	return t.Synthetic == o.Synthetic, nil
}

// apart reports two tasks that are known to be of different studies. Where one of
// them does not say its own, nobody knows that.
func (t Task) apart(o Task) bool {
	same, e := t.SameStudy(o)
	return t.Study != "" && o.Study != "" && e == nil && !same
}

// TaskOf reads a task, with the kind of its study as far as anything tells it.
func (s *Store) TaskOf(id string) (t Task, e error) {
	e = s.load("tasks/"+id+"/task.json", &t)
	return s.identify(t), e
}

func (s *Store) identify(t Task) Task {
	if s.Identify != nil {
		return s.Identify(t)
	}
	return t
}

// follows returns ErrConflict if the task that t continues is of another study. One
// that is missing or cannot be read says nothing.
func (s *Store) follows(t Task) error {
	if t.ContinuesFrom == "" {
		return nil
	}
	from, e := s.TaskOf(t.ContinuesFrom)
	if e != nil || from.ID != t.ContinuesFrom || !t.apart(from) {
		return nil
	}
	return fmt.Errorf("%w：任务 %s 不能接续任务 %s，两者属于不同的研究", ErrConflict, t.ID, from.ID)
}

// elsewhere reports a job whose own task is known to be of another study than what
// is decided there. Then it does not matter which tasks that one continues.
func (s *Store) elsewhere(j *Job, decided Task) bool {
	of, e := s.TaskOf(j.TaskID)
	return e == nil && of.ID == j.TaskID && of.apart(decided)
}

// Repeats reports whether a task is the one that was stored before. One that was
// stored without its kind stays as it is, and is the same with either.
func (t Task) Repeats(old Task) bool {
	if old.Synthetic == Unsaid {
		t.Synthetic = Unsaid
	}
	return t == old
}
