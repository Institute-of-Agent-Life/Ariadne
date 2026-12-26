// Package impact says what a change of a script, figure, citation or
// measurement touches. Only what surely leaves every result alone is cosmetic.
// Whatever cannot be told is left to the researcher.
package impact

import (
	"cmp"
	"slices"
)

type Class string

const (
	Cosmetic   Class = "cosmetic"
	Sample     Class = "sample"
	Definition Class = "definition"
	Model      Class = "model"
	Value      Class = "value"
	Withdrawn  Class = "withdrawn"
)

type State string

const (
	Decided   State = "decided"
	Undecided State = "undecided"
)

// Verdict is the answer for one change. An undecided one may already name the
// classes that are certain. It is never cosmetic.
type Verdict struct {
	State   State   `json:"state"`
	Classes []Class `json:"classes"`
	Basis   []Basis `json:"basis"`
}

// Basis is one reason of a verdict and where it stands. Line and column count
// from one, in code points. They are zero for what has no place in a text.
type Basis struct {
	Part   string `json:"part"`
	Side   string `json:"side,omitempty"`
	Line   int    `json:"line,omitempty"`
	Column int    `json:"column,omitempty"`
	Token  string `json:"token,omitempty"`
	Rule   string `json:"rule"`
	Reason string `json:"reason"`
}

const (
	Old = "old"
	New = "new"
)

// Cosmetic is the only question that lets a product stay as it is.
func (v Verdict) Cosmetic() bool {
	return v.State == Decided && slices.Equal(v.Classes, []Class{Cosmetic})
}

func decided(basis []Basis, classes ...Class) Verdict {
	return Verdict{Decided, classes, basis}
}
func undecided(basis ...Basis) Verdict { return Verdict{Undecided, []Class{}, basis} }

// join is the verdict on a change with several parts. One part that cannot be
// told keeps the whole open, whatever is certain about the others.
func join(parts ...Verdict) Verdict {
	out := Verdict{Decided, []Class{}, []Basis{}}
	for _, v := range parts {
		if v.State != Decided {
			out.State = Undecided
		}
		out.Classes = append(out.Classes, v.Classes...)
		out.Basis = append(out.Basis, v.Basis...)
	}
	slices.SortFunc(out.Classes, func(a, b Class) int { return cmp.Compare(a, b) })
	out.Classes = slices.Compact(out.Classes)
	if out.State == Undecided || len(out.Classes) > 1 {
		out.Classes = slices.DeleteFunc(out.Classes, func(c Class) bool { return c == Cosmetic })
	}
	if len(out.Classes) == 0 {
		out.State = Undecided
	}
	return out
}
