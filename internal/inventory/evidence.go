package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// ErrRun hides what the archive says about a run, because that names its place.
var ErrRun = errors.New("无法读取这次运行，或它的封存与登记不符")

type estimate struct{ estimate, se string }

// fit is a report of all terms of a model. A run may have several, or none.
type fit struct {
	unread bool // it says that it is one, and cannot be read
	n      string
	terms  map[string][]estimate
}

// evidence is what an archived run says about its own estimate. It comes from
// the sealed files only, and reading it writes nothing.
type evidence struct {
	run        refs.Ref
	manifest   baseline.Manifest
	record     baseline.Record
	model      *estmodel.Model // nil when the run has no report that holds up
	fits       []fit
	period     []string
	data       []string             // the inputs that the variables of the model come from, nil when not known
	comparison *baseline.Comparison // nil when nobody compared the run
	compared   string               // digest of the comparison
	reference  string               // digest of the file that the run was compared with
	probes     []Probe
	used       []baseline.Entry // the sealed files that this was read from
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
	e := &evidence{run: r, manifest: v.Manifest, record: v.Record}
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
	if e.fits, err = s.fits(v); err != nil {
		return nil, ErrRun
	}
	e.audit(v)
	e.used = e.sources()
	return e, nil
}

// audit reads what the run registers about its data: the months, and which input
// each variable of the model comes from.
func (e *evidence) audit(v *baseline.VerifiedRun) {
	var x struct {
		Time    struct{ Range []string }
		Sources []struct{ ID, Table string }
	}
	b, err := estmodel.File(v, "support", "audit.json")
	if err != nil || json.Unmarshal(b, &x) != nil {
		return
	}
	e.period = x.Time.Range
	if e.model == nil {
		return
	}
	tables := map[string]string{}
	for _, s := range x.Sources {
		if _, twice := tables[s.ID]; twice || !slices.Contains(e.files("input"), s.Table) {
			return
		}
		tables[s.ID] = s.Table
	}
	names := append([]string{e.model.Expected.Outcome}, e.model.Expected.Terms...)
	if w, ok := e.model.Expected.Weights.(string); ok {
		names = append(names, w)
	}
	var data []string
	for _, name := range names {
		from := e.model.Declaration.Variables[name]
		id := from.Source
		if from.Lag != nil {
			id = from.Lag.Source
		}
		if from.Unit != "" || tables[id] == "" {
			return // made from several files, or not registered
		}
		data = append(data, tables[id])
	}
	e.data = ordered(data)
}

// sources lists the sealed files that the evidence was read from. The data and
// the outputs that nothing was taken from are left out, because they can be large.
func (e *evidence) sources() []baseline.Entry {
	keep := map[string]bool{"manifest.json": true}
	for _, f := range e.manifest.Files {
		keep["evidence/files/"+f.Path] = f.Role != "input"
	}
	for _, p := range e.record.EnvProbes {
		keep[p.Stdout] = true
	}
	for _, o := range e.record.Outputs {
		keep["outputs/"+o.Path] = path.Ext(o.Path) == ".json"
	}
	if x := e.manifest.Extract; x != nil {
		keep["outputs/"+x.Block.File] = true
		if x.Sample != nil {
			keep["outputs/"+x.Sample.File] = true
		}
	}
	if e.model != nil {
		keep["outputs/"+e.model.Declaration.Output] = true
	}
	return slices.DeleteFunc(slices.Clone(e.record.Inventory), func(x baseline.Entry) bool {
		return !keep[x.Path] && !strings.HasPrefix(x.Path, "evidence/reference/")
	})
}

// unchanged reads the files again that the evidence came from. It takes no lock,
// so it can be asked just before something is published.
func (s *Store) unchanged(ctx context.Context, e *evidence) error {
	root, err := os.OpenRoot(filepath.Join(s.Runs, e.run.ID))
	if err != nil {
		return ErrRun
	}
	defer root.Close()
	for _, x := range append([]baseline.Entry{{Path: "run.json", SHA256: e.run.SHA256}}, e.used...) {
		f, err := root.OpenFile(x.Path, openFlags, 0)
		if err != nil {
			return ErrRun
		}
		r, err := digest(ctx, f, 0)
		f.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !r.steady || r.sha256 != x.SHA256 {
			return ErrRun
		}
	}
	if b, err := s.sealed(e.run.ID, "comparison.json"); err != nil || digestOf(b) != e.compared {
		return ErrRun
	}
	return nil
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

const (
	fitSchema = "ariadne.fit/v1"
	fitMost   = 64 << 20 // bytes of a report that is read
)

// fits reads the reports of all terms. One that cannot be read is kept as such,
// because a run that has a report is not one without.
func (s *Store) fits(v *baseline.VerifiedRun) (out []fit, err error) {
	for _, o := range v.Record.Outputs {
		if path.Ext(o.Path) != ".json" || o.Error != "" {
			continue
		}
		if o.Size > fitMost {
			head, err := s.start(v.Record.RunID, "outputs/"+o.Path)
			if err != nil {
				return nil, err
			}
			if bytes.Contains(head, []byte(fitSchema)) {
				out = append(out, fit{unread: true})
			}
			continue
		}
		b, err := estmodel.File(v, "output", o.Path)
		if err != nil {
			return nil, err
		}
		if x, ok := readFit(b); ok {
			out = append(out, x)
		}
	}
	return out, nil
}

func readFit(b []byte) (fit, bool) {
	if !bytes.Contains(b, []byte(fitSchema)) {
		return fit{}, false
	}
	var x struct {
		Schema string      `json:"schema"`
		N      json.Number `json:"n"`
		Terms  []struct {
			Name     string      `json:"name"`
			Estimate json.Number `json:"estimate"`
			SE       json.Number `json:"se"`
		} `json:"terms"`
	}
	_, err := contrast.DecodeUnique(b, &x)
	if err == nil && x.Schema != fitSchema {
		return fit{}, false
	}
	if err != nil {
		return fit{unread: true}, true
	}
	out := fit{n: x.N.String(), terms: map[string][]estimate{}}
	for _, t := range x.Terms {
		out.terms[t.Name] = append(out.terms[t.Name], estimate{t.Estimate.String(), t.SE.String()})
	}
	return out, true
}

// start is the beginning of a sealed file.
func (s *Store) start(run, name string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Join(s.Runs, run))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(name, openFlags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, headBytes))
}

func (e *evidence) files(role string) (out []string) {
	for _, f := range e.manifest.Files {
		if f.Role == role {
			out = append(out, f.Path)
		}
	}
	return out
}

// pick is what a report says about a field, and what is wrong with that.
func (f fit) pick(term string, as field) (value, gap string) {
	list := f.terms[term]
	switch {
	case f.unread:
		return "", "unread"
	case as == fieldN:
		value = f.n
	case len(list) > 1:
		return "", "repeated"
	case len(list) == 1 && as == fieldSE:
		value = list[0].se
	case len(list) == 1:
		value = list[0].estimate
	}
	if value == "" {
		return "", "absent"
	}
	return value, ""
}

// value is what the run gives for a field, and why its reports do not support it
// at the precision of the table. A run without a report of all terms has only the
// focal one.
func (e *evidence) value(term string, as field, decimals int) (value, gap string) {
	switch i := e.model.Report.Inference; {
	case as == fieldN:
		value = strconv.Itoa(e.model.Report.N)
	case term == e.model.Report.Term && as == fieldSE:
		value = i.SE.String()
	case term == e.model.Report.Term:
		value = i.Estimate.String()
	}
	for _, f := range e.fits {
		other, bad := f.pick(term, as)
		if value == "" {
			value = other
		}
		if bad == "" && !sameNumber(value, other, as, decimals) {
			bad = "different"
		}
		if gap == "" {
			gap = bad
		}
	}
	return value, gap
}

// sameNumber compares a count exactly, and anything else as the table shows it.
func sameNumber(a, b string, as field, decimals int) bool {
	if as == fieldN && plainNumber.MatchString(b) {
		x, one := new(big.Rat).SetString(a)
		y, two := new(big.Rat).SetString(b)
		return one && two && x.Cmp(y) == 0
	}
	x, _, one := round(a, decimals)
	y, _, two := round(b, decimals)
	return one && two && x == y
}

var intercept = regexp.MustCompile(`(?i)^(?:constant|_cons|\(?intercept\)?|常数项|截距)$`)

// knows reports whether the model of the run has a term.
func (e *evidence) knows(term string) bool {
	return slices.Contains(e.model.Expected.Terms, term) || intercept.MatchString(term)
}
