package trust

import (
	"errors"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
)

// ErrFrame says that a run does not show what it was estimated on.
var ErrFrame = errors.New("模型框与估计样本不同，或无法核对")

// Frame is the table that a run was estimated on.
type Frame struct {
	Columns []string
	Rows    [][]string
}

// ReadFrame finds the model frame of a run where its audit declaration says, and
// holds the keys to the sample that its report was checked with.
func ReadFrame(v *baseline.VerifiedRun, m *estmodel.Model) (*Frame, error) {
	raw, err := estmodel.File(v, "support", "audit.json")
	if err != nil {
		return nil, errors.Join(ErrFrame, err)
	}
	d, err := studydecl.Audit(raw)
	if err == nil {
		_, err = estmodel.File(v, "output", d.Frame.File)
	}
	if err != nil {
		return nil, errors.Join(ErrFrame, err)
	}
	r, err := v.CSV("outputs/" + d.Frame.File)
	if err != nil || r == nil {
		return nil, errors.Join(ErrFrame, err)
	}
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 {
		return nil, errors.Join(ErrFrame, err)
	}
	f := &Frame{rows[0], rows[1:]}
	at := f.Column(d.Frame.Key)
	if at < 0 {
		return nil, ErrFrame
	}
	keys := []string{}
	for _, row := range f.Rows {
		keys = append(keys, row[at])
	}
	if slices.Sort(keys); !slices.Equal(keys, m.Keys) {
		return nil, ErrFrame
	}
	return f, nil
}

// Column is the place of a column, and negative if there is not exactly one.
func (f *Frame) Column(name string) int {
	i := slices.Index(f.Columns, name)
	if i < 0 || slices.Contains(f.Columns[i+1:], name) {
		return -1
	}
	return i
}
