package inventory

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// ErrRun hides what the archive says about a run, because that names its place.
var ErrRun = errors.New("无法读取这次运行，或它的封存与登记不符")

type estimate struct{ estimate, se string }

// evidence is what an archived run says about its own estimate. It comes from
// the sealed files only, and reading it writes nothing.
type evidence struct {
	run        refs.Ref
	manifest   baseline.Manifest
	record     baseline.Record
	model      *estmodel.Model // nil when the run has no report that holds up
	terms      map[string]estimate
	period     []string
	comparison *baseline.Comparison // nil when nobody compared the run
	compared   string               // digest of the comparison
	reference  string               // digest of the file that the run was compared with
	probes     []Probe
	mapped     []string // what the scripts of the run are called in the directory
}

func (s *Store) trusted(study refs.Study, r refs.Ref) error {
	if r.Kind != "run" || r.Study != study || r.Version != 0 || !fs.ID(r.ID) {
		return invalid("run")
	}
	if s.Trust == nil {
		return ErrUnwired
	}
	return s.Trust.Check(study, r.ID, r.SHA256)
}

func (s *Store) evidence(study refs.Study, r refs.Ref, use string) (*evidence, error) {
	if err := s.trusted(study, r); err != nil {
		return nil, err
	}
	if err := s.allowed(study, use, Target{Run: r.ID, SHA256: r.SHA256}); err != nil {
		return nil, err
	}
	before, err := s.sealed(r.ID, "comparison.json")
	if err != nil {
		return nil, ErrRun
	}
	// Opening checks a comparison that is there against the sealed files.
	v, err := baseline.OpenVerified(filepath.Join(s.Runs, r.ID))
	if err != nil {
		return nil, ErrRun
	}
	defer v.Close()
	after, err := s.sealed(r.ID, "comparison.json")
	if err != nil || v.RunSHA256() != r.SHA256 || digestOf(before) != digestOf(after) {
		return nil, ErrRun
	}
	e := &evidence{run: r, manifest: v.Manifest, record: v.Record, terms: map[string]estimate{}}
	_, m, err := s.ScriptMap(study)
	if err != nil {
		return nil, err
	}
	for _, x := range m.Entries {
		if x.Run == r {
			e.mapped = append(e.mapped, x.DirPath)
		}
	}
	if after != nil {
		e.comparison, e.compared = new(baseline.Comparison), fs.Hash(after)
		if json.Unmarshal(after, e.comparison) != nil || e.comparison.RunJSONSHA256 != r.SHA256 {
			return nil, ErrRun
		}
	}
	for _, p := range v.Record.EnvProbes {
		b, _ := v.Evidence(p.Stdout)
		e.probes = append(e.probes, Probe{p.Name, clipped(strings.ToValidUTF8(strings.TrimSpace(string(b)), "�"))})
	}
	if x := v.Manifest.Extract; x != nil {
		if b, err := v.Evidence("evidence/reference/" + v.Manifest.Reference.Files[x.Block.File]); err == nil {
			e.reference = fs.Hash(b)
		}
	}
	if m, err := estmodel.Check(v); err == nil {
		e.model = m
	}
	e.fit(v)
	var audit struct {
		Time struct{ Range []string }
	}
	if b, err := estmodel.File(v, "support", "audit.json"); err == nil && json.Unmarshal(b, &audit) == nil {
		e.period = audit.Time.Range
	}
	return e, nil
}

func digestOf(b []byte) string {
	if b == nil {
		return ""
	}
	return fs.Hash(b)
}

// sealed reads a file at the top of a run, or nothing if there is none. A
// comparison is only ever read, because to make one writes into the archive.
func (s *Store) sealed(run, name string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Join(s.Runs, run))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(name, openFlags, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, ErrRun
	}
	return io.ReadAll(f)
}

// fit reads the estimates of all terms, if the run reports them.
func (e *evidence) fit(v *baseline.VerifiedRun) {
	for _, o := range v.Record.Outputs {
		if filepath.Ext(o.Path) != ".json" || o.Error != "" || o.Size > standard.table {
			continue
		}
		b, err := estmodel.File(v, "output", o.Path)
		var x struct {
			Schema string
			Terms  []struct {
				Name         string
				Estimate, SE json.Number
			}
		}
		if err != nil || json.Unmarshal(b, &x) != nil || x.Schema != "ariadne.fit/v1" {
			continue
		}
		for _, t := range x.Terms {
			e.terms[t.Name] = estimate{t.Estimate.String(), t.SE.String()}
		}
	}
}

func (e *evidence) files(role string) (out []string) {
	for _, f := range e.manifest.Files {
		if f.Role == role {
			out = append(out, f.Path)
		}
	}
	return out
}

// value is what the run gives for a field, and whether its two reports agree on
// it at the precision of the table.
func (e *evidence) value(term string, as field, decimals int) (string, bool) {
	if as == fieldN {
		return strconv.Itoa(e.model.Report.N), true
	}
	pick := func(x estimate) string {
		if as == fieldSE {
			return x.se
		}
		return x.estimate
	}
	other, listed := e.terms[term]
	if term != e.model.Report.Term {
		return pick(other), listed
	}
	i := e.model.Report.Inference
	value := pick(estimate{i.Estimate.String(), i.SE.String()})
	a, _, one := round(value, decimals)
	b, _, two := round(pick(other), decimals)
	return value, !listed || one && two && a == b
}

var intercept = regexp.MustCompile(`(?i)^(?:constant|_cons|\(?intercept\)?|常数项|截距)$`)

// knows reports whether the model of the run has a term.
func (e *evidence) knows(term string) bool {
	return slices.Contains(e.model.Expected.Terms, term) || intercept.MatchString(term)
}
