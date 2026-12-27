package origins

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/measure"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Measures is the *measure.Store. It is asked while locks are held and takes none.
type Measures interface {
	// Studies lists those that have measured anything.
	Studies() ([]refs.Study, error)
	// Tables lists the files that were made for runs to read. With an error it gives
	// those that it could read.
	Tables(refs.Study) ([]measure.Table, error)
	// Datasets lists what a measurement or a leak check was made from.
	Datasets(of refs.Ref) ([]refs.Ref, error)
}

var _ Measures = (*measure.Store)(nil)

// Round is that of access.Origins. It reads the tables of a study once for all runs.
func (s *Store) Round() access.Origins { return s.round() }

func (s *Store) round() *Store {
	next := *s
	next.given = map[refs.Study][]measure.Table{}
	return &next
}

// tables are those of a study. What could not be read is asked again.
func (s *Store) tables(study refs.Study) ([]measure.Table, error) {
	if list, ok := s.given[study]; ok {
		return list, nil
	}
	list, err := s.Measures.Tables(study)
	if err == nil {
		s.given[study] = list
	}
	return list, err
}

// sidecar stands beside the table of a measurement and says which one it is.
type sidecar struct {
	Study       refs.Study `json:"study"`
	Measurement refs.Ref   `json:"measurement"`
	CSV         string     `json:"csv_sha256"`
}

// measured adds what the tables among the inputs of a run were made from. One that
// cannot be followed is an error, because nobody knows what it rests on. That a run has
// the table of a study does not make it a run of that study: only its declaration, its
// base and its notes say which one it is of. If none does, all of it is compared with
// what is over in every study.
func (s *Store) measured(r *baseline.Registered, x *access.Run) error {
	if s.Measures == nil {
		if slices.ContainsFunc(x.Inputs, func(in access.Input) bool { return !in.Script }) {
			return refs.ErrKind
		}
		return nil
	}
	if err := s.noted(r, x); err != nil {
		return err
	}
	find, err := s.finder(x)
	if err != nil {
		return err
	}
	for i := range x.Inputs {
		in := &x.Inputs[i]
		for _, t := range find(in.SHA256) {
			of, err := s.behind(t.Of)
			if err != nil {
				return err
			}
			made(in, of)
		}
	}
	return nil
}

// noted follows the files that are called notes. One of them says what it is of even if
// it is not as it was given out, and must not be passed over. The table that it names is
// known by its own digest.
func (s *Store) noted(r *baseline.Registered, x *access.Run) error {
	for i, f := range x.Inputs {
		if !strings.HasPrefix(f.Path, evidence) || !strings.EqualFold(path.Base(f.Path), "measurement.json") {
			continue
		}
		raw, err := r.Evidence(f.Path)
		if err != nil {
			return err
		}
		var side sidecar
		if err = fs.Decode(raw, &side); err != nil {
			return err
		}
		if side.Measurement.Study != side.Study || side.Measurement.Kind != "measurement" || !fs.ID(side.Study.ID) {
			return refs.ErrDamaged
		}
		of, err := s.behind(side.Measurement)
		if err != nil {
			return err
		}
		if err = s.gave(side); err != nil {
			return fmt.Errorf("%w：%s", err, f.Path)
		}
		if made(&x.Inputs[i], of); !slices.Contains(x.Measured, side.Study) {
			x.Measured = append(x.Measured, side.Study)
		}
	}
	return nil
}

// gave refuses a note on a table that its measurement never gave out. Any file could be
// passed off as one of another batch by it.
func (s *Store) gave(side sidecar) error {
	list, err := s.tables(side.Study)
	if err == nil && !slices.Contains(list, measure.Table{SHA256: side.CSV, Of: side.Measurement}) {
		err = refs.ErrDamaged
	}
	return err
}

// finder gives the tables that a file can be, by its digest. Those of the studies that
// the run is of come first. If it is of none, all studies count. Another study can
// have the same bare numbers by chance, and what is damaged there stops only itself.
func (s *Store) finder(x *access.Run) (func(sha256 string) []measure.Table, error) {
	all, err := s.Measures.Studies()
	if err != nil {
		return nil, err
	}
	own := slices.Clone(x.Measured)
	if x.Study != nil {
		own = append(own, *x.Study)
	}
	if len(own) == 0 {
		own = all
	}
	mine, others := map[string][]measure.Table{}, map[string][]measure.Table{}
	for _, study := range own {
		list, err := s.tables(study)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			mine[t.SHA256] = append(mine[t.SHA256], t)
		}
	}
	for _, study := range all {
		if slices.Contains(own, study) {
			continue
		}
		list, _ := s.tables(study)
		for _, t := range list {
			if !t.Bare {
				others[t.SHA256] = append(others[t.SHA256], t)
			}
		}
	}
	maps.DeleteFunc(others, func(sha string, _ []measure.Table) bool { return len(mine[sha]) > 0 })
	maps.Copy(mine, others)
	return func(sha256 string) []measure.Table { return mine[sha256] }, nil
}

func made(in *access.Input, of []refs.Ref) {
	for _, r := range of {
		if !slices.Contains(in.Of, r) {
			in.Of = append(in.Of, r)
		}
	}
}

// behind lists the batches of a measurement or a leak check with their files.
func (s *Store) behind(ref refs.Ref) ([]refs.Ref, error) {
	list, err := s.Measures.Datasets(ref)
	if err != nil {
		return nil, err
	}
	out := []refs.Ref{}
	for _, d := range list {
		of, err := s.dataset(d, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, of...)
	}
	if len(out) == 0 {
		return nil, refs.ErrNotFound
	}
	return out, nil
}
