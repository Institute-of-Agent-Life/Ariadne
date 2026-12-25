package origins

import (
	"encoding/json"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/access"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const evidence = "evidence/files/"

// Run is that of access.Origins. It says the same about a run after files of it were
// erased. Whether the others are as they were is not asked here.
func (s *Store) Run(id string) (access.Run, error) {
	if !fs.ID(id) {
		return access.Run{}, refs.ErrInvalid
	}
	if s.Erased != nil {
		old, err := s.Erased(id)
		if err != nil {
			return access.Run{}, err
		}
		if old.State == access.Gap {
			return old.Made, nil
		}
	}
	r, err := baseline.OpenRegistered(filepath.Join(s.Runs, id))
	if err != nil {
		return access.Run{}, err
	}
	defer r.Close()
	x := access.Run{ID: id, SHA256: r.RunSHA256(), Measured: []refs.Study{}, Inputs: []access.Input{}, Outputs: []access.Input{}}
	if d := r.Record.Derivation; d != nil {
		if !fs.ID(d.BaseRun) {
			return access.Run{}, refs.ErrDamaged
		}
		x.Base = d.BaseRun
	}
	if x.Study, err = declared(r); err != nil {
		return access.Run{}, err
	}
	if err = files(r, &x); err == nil {
		err = s.replaced(r.Record.Derivation, &x)
	}
	if err == nil {
		err = s.measured(r, &x)
	}
	return x, err
}

// replaced adds the runs of which the outputs took the place of inputs. Only the
// proposal of a run says so.
func (s *Store) replaced(d *baseline.Derivation, x *access.Run) error {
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
	if p.ContentSHA256 != d.ContentSHA256 || p.Base.Run != d.BaseRun || len(p.Replace) != len(d.Replace) {
		return refs.ErrDamaged
	}
	for i, r := range p.Replace {
		if r.Path != d.Replace[i].Path || r.SHA256 != d.Replace[i].SHA256 {
			return refs.ErrDamaged
		}
		if r.Source.Output == nil {
			continue
		}
		n := slices.IndexFunc(x.Inputs, func(in access.Input) bool { return in.Path == evidence+r.Path })
		if n < 0 {
			return refs.ErrDamaged
		}
		x.Inputs[n].Of = append(x.Inputs[n].Of, r.Source.Output.Run)
	}
	return nil
}

// declared is the study that the only declaration of a run names, or nil if there is
// none that can be understood.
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
	id, ok := lineage.Declared(raw, m.Synthetic)
	if !ok {
		return nil, nil
	}
	return &refs.Study{ID: id, Synthetic: m.Synthetic}, nil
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

// sidecar stands beside the table of a measurement and says which one it is.
type sidecar struct {
	Study       refs.Study `json:"study"`
	Measurement refs.Ref   `json:"measurement"`
	CSV         string     `json:"csv_sha256"`
}

// measured adds what the measurements among the inputs of a run were made from. One
// that cannot be followed is an error, because nobody knows what it rests on.
func (s *Store) measured(r *baseline.Registered, x *access.Run) error {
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
		if side.Measurement.Study != side.Study || !fs.ID(side.Study.ID) {
			return refs.ErrDamaged
		}
		if s.Measured == nil {
			return refs.ErrKind
		}
		of, err := s.behind(side.Measurement)
		if err != nil {
			return err
		}
		if !slices.Contains(x.Measured, side.Study) {
			x.Measured = append(x.Measured, side.Study)
		}
		for n := range x.Inputs {
			if in := &x.Inputs[n]; n == i || in.SHA256 == side.CSV {
				in.Of = append(in.Of, of...)
			}
		}
	}
	return nil
}

// behind lists the batches of a measurement with their files.
func (s *Store) behind(measurement refs.Ref) ([]refs.Ref, error) {
	list, err := s.Measured(measurement)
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
