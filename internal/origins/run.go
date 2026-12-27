package origins

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/measure"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const evidence = "evidence/files/"

// Run is that of access.Origins. It says the same about a run after files of it were
// erased.
func (s *Store) Run(id string) (access.Run, error) {
	if s.given == nil {
		s = s.round()
	}
	x, r, err := s.named(id)
	if err != nil || r == nil {
		return x, err
	}
	defer r.Close()
	if err = s.replaced(r, &x); err != nil {
		return x, err
	}
	known, err := s.wired(&x)
	if known {
		err = s.tabled(&x)
	}
	return x, err
}

// named reads a run with what it says of its base and its study. Of one with erased
// files, that and all the rest is on record, and then nothing is open.
func (s *Store) named(id string) (access.Run, *baseline.Registered, error) {
	x, r, err := s.archived(id)
	if err != nil || r == nil {
		return x, nil, err
	}
	if d := r.Record.Derivation; d != nil {
		if x.Base = d.BaseRun; !fs.ID(d.BaseRun) {
			err = refs.ErrDamaged
		} else {
			err = s.sealed("基准运行", d.BaseRun, d.BaseRunSHA256)
		}
	}
	if err == nil {
		x.Study, err = declared(r)
	}
	if err == nil && s.Measures != nil {
		err = s.noted(r, &x)
	}
	if err != nil {
		r.Close()
		return access.Run{}, nil, err
	}
	return x, r, nil
}

// archived reads a run with the list of its files. Of one with erased files, that is
// all there is to read, and then nothing is open. A file that is lost without having
// been erased changes no answer: the record is whole, and only by what it says can the
// run be found to rest on something withdrawn. Whoever reads its files, or builds on
// them, asks the archive whether they are all there.
func (s *Store) archived(id string) (access.Run, *baseline.Registered, error) {
	if !fs.ID(id) {
		return access.Run{}, nil, refs.ErrInvalid
	}
	if s.Erased != nil {
		old, err := s.Erased(id)
		if err != nil {
			return access.Run{}, nil, err
		}
		if old.State == access.Gap {
			return old.Made, nil, nil
		}
	}
	r, err := baseline.OpenRegistered(filepath.Join(s.Runs, id))
	if err != nil {
		return access.Run{}, nil, err
	}
	x := access.Run{ID: id, SHA256: r.RunSHA256(), Measured: []refs.Study{}, Inputs: []access.Input{}, Outputs: []access.Input{}}
	if err = files(r, &x); err != nil {
		r.Close()
		return access.Run{}, nil, err
	}
	return x, r, nil
}

// sealed compares a run that another one names with the digest that it is named by.
func (s *Store) sealed(what, id, sha256 string) error {
	x, r, err := s.archived(id)
	if err == nil && x.SHA256 != sha256 {
		err = refs.ErrDigest
	}
	if r != nil {
		r.Close()
	}
	if err != nil {
		return fmt.Errorf("%w：%s %s", err, what, id)
	}
	return nil
}

// replaced adds the runs of which the outputs took the place of inputs. Only the
// proposal of a run says so. A script from another run is not followed: it is the work
// of the researcher and stays whatever is withdrawn, as it does in a plan. A file of a
// measurement has to be one that it gave out as such.
func (s *Store) replaced(r *baseline.Registered, x *access.Run) error {
	d := r.Record.Derivation
	if d == nil || len(d.Replace) == 0 {
		return nil
	}
	if x.Study == nil {
		return refs.ErrDamaged
	}
	raw, err := s.Raw.Journal.Root.ReadFile("proposals/" + d.Proposal + "/proposal.json")
	if err != nil {
		return err
	}
	p, err := branch.ParseProposal(raw, d.Proposal, *x.Study)
	if err != nil {
		return err
	}
	if p.ContentSHA256 != d.ContentSHA256 || p.Base.Run != d.BaseRun || p.Base.RunSHA256 != d.BaseRunSHA256 || len(p.Replace) != len(d.Replace) {
		return refs.ErrDamaged
	}
	for i, y := range p.Replace {
		n := slices.IndexFunc(x.Inputs, func(in access.Input) bool { return in.Path == evidence+y.Path && in.SHA256 == y.SHA256 })
		role := slices.ContainsFunc(r.Record.Files, func(f baseline.FileRecord) bool { return f.Path == y.Path && f.Role == y.Role })
		if want := (baseline.Replacement{Path: y.Path, Role: y.Role, OldSHA256: y.Old, SHA256: y.SHA256}); n < 0 || !role || d.Replace[i] != want {
			return fmt.Errorf("%w：替换的 %s", refs.ErrDamaged, y.Path)
		}
		if of := y.Source.Measurement; of != nil {
			form := measure.CSV
			if y.Source.File == "sidecar" {
				form = measure.Note
			}
			list, err := s.replacing(measure.Table{SHA256: y.SHA256, Of: *of, As: form})
			if err != nil {
				return fmt.Errorf("%w：替换的 %s", err, y.Path)
			}
			made(&x.Inputs[n], list)
		}
		if y.Source.Output == nil {
			continue
		}
		from := y.Source.Output.Run
		if err = s.sealed("来源运行", from.ID, from.SHA256); err != nil {
			return err
		}
		x.Inputs[n].Of = append(x.Inputs[n].Of, from)
	}
	return nil
}

// replacing follows a file that a proposal says is of a measurement.
func (s *Store) replacing(t measure.Table) ([]refs.Ref, error) {
	if s.Measures == nil {
		return nil, refs.ErrKind
	}
	if err := s.gave(t); err != nil {
		return nil, err
	}
	return s.behind(t)
}

// declared is the study that the only declaration of a run names, or nil if there is
// none that can be understood. One that does not agree with the manifest on whether
// the study is synthetic is no missing one.
func declared(r *baseline.Registered) (*refs.Study, error) {
	raw, err := r.Evidence("manifest.json")
	if err != nil {
		return nil, err
	}
	var m baseline.Manifest
	if json.Unmarshal(raw, &m) != nil {
		return nil, nil
	}
	list := slices.DeleteFunc(m.Files, func(f baseline.Source) bool {
		return f.Role != "support" || !strings.HasSuffix(f.Path, ".lineage.json")
	})
	if len(list) != 1 || !slices.Contains(r.Record.Inventory, baseline.Entry{Path: evidence + list[0].Path, SHA256: list[0].SHA256}) {
		return nil, nil
	}
	if raw, err = r.Evidence(evidence + list[0].Path); err != nil {
		return nil, err
	}
	study, ok := lineage.Declared(raw)
	if !ok {
		return nil, nil
	}
	if study.Synthetic != m.Synthetic {
		return nil, access.ErrStudy
	}
	return &study, nil
}

// files lists all of a run but its own record. What it was given counts as input, and
// so does what it was compared with.
func files(r *baseline.Registered, x *access.Run) error {
	roles := map[string]string{}
	for _, f := range r.Record.Files {
		roles[evidence+f.Path] = f.Role
	}
	for _, f := range r.Record.Inventory {
		in := access.Input{Path: f.Path, SHA256: f.SHA256, Of: []refs.Ref{}}
		switch {
		case f.Path == "manifest.json":
			in.Script = true
		case strings.HasPrefix(f.Path, evidence):
			// Another file that supports a run can be data, whatever it is called.
			in.Script = roles[f.Path] == "script" || roles[f.Path] == "support" && (strings.HasSuffix(f.Path, ".lineage.json") || f.Path == evidence+"levers.json")
		case !strings.HasPrefix(f.Path, "evidence/"):
			x.Outputs = append(x.Outputs, in)
			continue
		}
		x.Inputs = append(x.Inputs, in)
	}
	beside, err := r.Beside()
	for _, f := range beside {
		x.Outputs = append(x.Outputs, access.Input{Path: f.Path, SHA256: f.SHA256, Of: []refs.Ref{}})
	}
	return err
}
