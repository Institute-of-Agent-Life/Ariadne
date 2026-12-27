package origins

import (
	"fmt"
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
	// Mention says where the damaged records of a study name a file, if they do.
	Mention(study refs.Study, sha256 string) error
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

// measured adds what the tables among the inputs of an archived run were made from.
func (s *Store) measured(r *baseline.Registered, x *access.Run) error {
	if known, err := s.wired(x); !known {
		return err
	}
	if err := s.noted(r, x); err != nil {
		return err
	}
	return s.tabled(x)
}

// Trace is that of access.Origins. A run that is about to start has no bytes to show,
// so a file that is called a note has to be one as it was given out, or the caller has
// to say where it is from.
func (s *Store) Trace(x access.Run) (access.Run, error) {
	if s.given == nil {
		s = s.round()
	}
	if known, err := s.wired(&x); !known {
		return x, err
	}
	all, err := s.Measures.Studies()
	if err != nil {
		return x, err
	}
	for i := range x.Inputs {
		in := &x.Inputs[i]
		if !note(in.Path) {
			continue
		}
		found := false
		for _, study := range all {
			list, _ := s.tables(study) // of the study that it is of, tabled refuses what is damaged
			for _, t := range list {
				if t.As != measure.Note || t.SHA256 != in.SHA256 {
					continue
				}
				if found = true; !slices.Contains(x.Measured, study) {
					x.Measured = append(x.Measured, study)
				}
			}
		}
		if !found && len(in.Of) == 0 {
			return x, fmt.Errorf("%w：%s", refs.ErrDamaged, in.Path)
		}
	}
	return x, s.tabled(&x)
}

// wired says whether there is anything to ask about a run. Without the measurements only
// a run without data has a known origin.
func (s *Store) wired(x *access.Run) (bool, error) {
	if s.Measures == nil && slices.ContainsFunc(x.Inputs, func(in access.Input) bool { return !in.Script }) {
		return false, refs.ErrKind
	}
	return s.Measures != nil, nil
}

// tabled follows each input that is a table. One that cannot be followed is an error,
// because nobody knows what it rests on. That a run has the table of a study does not
// make it a run of that study: only its declaration, its base and its notes say which
// one it is of. If none does, all of it is compared with what is over in every study.
func (s *Store) tabled(x *access.Run) error {
	find, err := s.finder(x)
	if err != nil {
		return err
	}
	for i := range x.Inputs {
		in := &x.Inputs[i]
		list, err := find(in.SHA256)
		if err != nil {
			return fmt.Errorf("%w：%s", err, in.Path)
		}
		for _, t := range list {
			of, err := s.behind(t)
			if err != nil {
				return err
			}
			made(in, of)
		}
	}
	return nil
}

func note(file string) bool { return strings.EqualFold(path.Base(file), "measurement.json") }

// noted follows the files that are called notes. One of them says what it is of even if
// it is not as it was given out, and must not be passed over. The table that it names is
// known by its own digest.
func (s *Store) noted(r *baseline.Registered, x *access.Run) error {
	for i, f := range x.Inputs {
		if !strings.HasPrefix(f.Path, evidence) || !note(f.Path) {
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
		of, err := s.behind(measure.Table{SHA256: f.SHA256, Of: side.Measurement, As: measure.Note})
		if err != nil {
			return err
		}
		if err = s.gave(measure.Table{SHA256: side.CSV, Of: side.Measurement, As: measure.CSV}); err != nil {
			return fmt.Errorf("%w：%s", err, f.Path)
		}
		if made(&x.Inputs[i], of); !slices.Contains(x.Measured, side.Study) {
			x.Measured = append(x.Measured, side.Study)
		}
	}
	return nil
}

// gave refuses what a measurement never gave out as this. Any file could be passed off
// as one of another batch by it.
func (s *Store) gave(t measure.Table) error {
	list, err := s.tables(t.Of.Study)
	if err == nil && !slices.Contains(list, t) {
		err = refs.ErrDamaged
	}
	return err
}

// finder gives the tables that a file can be, by its digest. Those of the studies that
// the run is of come first. If it is of none, all studies count. Another study can have
// the same bare numbers by chance. What is damaged there stops only itself and what its
// records still name.
func (s *Store) finder(x *access.Run) (func(sha256 string) ([]measure.Table, error), error) {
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
	damaged := []refs.Study{}
	for _, study := range all {
		if slices.Contains(own, study) {
			continue
		}
		list, err := s.tables(study)
		if err != nil {
			damaged = append(damaged, study)
		}
		for _, t := range list {
			if t.As != measure.Bare {
				others[t.SHA256] = append(others[t.SHA256], t)
			}
		}
	}
	return func(sha256 string) ([]measure.Table, error) {
		if list := mine[sha256]; len(list) > 0 {
			return list, nil
		}
		for _, study := range damaged {
			if slices.ContainsFunc(others[sha256], func(t measure.Table) bool { return t.Of.Study == study }) {
				continue
			}
			if err := s.Measures.Mention(study, sha256); err != nil {
				return nil, err
			}
		}
		return others[sha256], nil
	}, nil
}

func made(in *access.Input, of []refs.Ref) {
	for _, r := range of {
		if !slices.Contains(in.Of, r) {
			in.Of = append(in.Of, r)
		}
	}
}

// behind lists the batches of a measurement or a leak check with their files, and the
// file that was made of them. That can be withdrawn by itself, in the study that made it.
func (s *Store) behind(t measure.Table) ([]refs.Ref, error) {
	list, err := s.Measures.Datasets(t.Of)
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
	return append(out, access.File(t.Of.Study, t.SHA256)), nil
}
