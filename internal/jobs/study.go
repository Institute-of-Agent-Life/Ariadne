package jobs

import (
	"errors"
	"fmt"
	"strconv"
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

// Identified returns ErrUnverified for a task that names a study without its kind.
func (t Task) Identified() error {
	if t.Study == "" || t.Synthetic != Unsaid {
		return nil
	}
	return fmt.Errorf("%w：任务 %s 没有写明研究 %s 是真实还是合成（synthetic）", ErrUnverified, t.ID, t.Study)
}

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

// Repeats reports whether a task is the one that was stored before. One that was
// stored without its kind stays as it is, and is the same with either.
func (t Task) Repeats(old Task) bool {
	if old.Synthetic == Unsaid {
		t.Synthetic = Unsaid
	}
	return t == old
}
