package inventory

import (
	"bytes"
	"cmp"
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

var yearMonth = regexp.MustCompile(`^[0-9]{4}-(?:0[1-9]|1[0-2])$`)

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
// each variable of the model comes from. The names of the fields are written out,
// because only then a second spelling of one is refused.
func (e *evidence) audit(v *baseline.VerifiedRun) {
	var x struct {
		Schema string `json:"schema"`
		Time   struct {
			Column string   `json:"column"`
			Format string   `json:"format"`
			Range  []string `json:"range"`
		} `json:"time"`
		Candidates struct {
			Entity string `json:"entity"`
			Time   string `json:"time"`
		} `json:"candidates"`
		Sources []struct {
			ID    string   `json:"id"`
			Table string   `json:"table"`
			Key   []string `json:"key"`
			Label struct {
				Product string `json:"product"`
				Month   string `json:"month"`
			} `json:"label"`
		} `json:"sources"`
	}
	b, err := estmodel.File(v, "support", "audit.json")
	if err != nil {
		return
	}
	// The same rules as those of the audit itself.
	months := &x.Time.Range
	if _, err = contrast.DecodeUnique(b, &x); err != nil || x.Schema != "ariadne.audit/v1" || x.Time.Format != "YYYY-MM" || x.Time.Column != x.Candidates.Time ||
		len(*months) != 2 || !yearMonth.MatchString((*months)[0]) || !yearMonth.MatchString((*months)[1]) || (*months)[0] > (*months)[1] {
		return
	}
	for _, s := range x.Sources {
		product, month := cmp.Or(s.Label.Product, x.Candidates.Entity), cmp.Or(s.Label.Month, x.Candidates.Time)
		if s.ID == "" || len(s.Key) != 2 || product == month || !slices.Contains(s.Key, product) || !slices.Contains(s.Key, month) {
			return
		}
	}
	e.period = *months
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
		keep["outputs/"+o.Path] = isJSON(o.Path)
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
	fitMost   = 64 << 20 // bytes of a report, or of one text in it, that are read
)

func isJSON(name string) bool { return strings.EqualFold(path.Ext(name), ".json") }

// fits reads the reports of all terms. One that cannot be read, or that may be a
// report, is kept as such, because a run that has a report is not one without.
func (s *Store) fits(v *baseline.VerifiedRun) (out []fit, err error) {
	for _, o := range v.Record.Outputs {
		if !isJSON(o.Path) || o.Error != "" {
			continue
		}
		x, is, err := s.fit(v, o.Path, o.Size)
		if err != nil {
			return nil, err
		}
		if is {
			out = append(out, x)
		}
	}
	return out, nil
}

func (s *Store) fit(v *baseline.VerifiedRun, name string, size int64) (fit, bool, error) {
	if size > fitMost {
		root, err := os.OpenRoot(filepath.Join(s.Runs, v.Record.RunID))
		if err != nil {
			return fit{}, false, err
		}
		defer root.Close()
		f, err := root.OpenFile("outputs/"+name, openFlags, 0)
		if err != nil {
			return fit{}, false, err
		}
		defer f.Close()
		return fit{unread: true}, maybeFit(f), nil
	}
	b, err := estmodel.File(v, "output", name)
	if err != nil || !maybeFit(bytes.NewReader(b)) {
		return fit{}, false, err
	}
	return readFit(b), true, nil
}

// maybeFit reads what a JSON text says that it is. Only a text that is one whole
// value and names something else is no report. The size of what is kept at one time
// is bounded, and not that of the text.
func maybeFit(r io.Reader) bool {
	part := &io.LimitedReader{R: r}
	d := json.NewDecoder(part)
	d.UseNumber()
	depth, key := 0, true // key is true where the next string at depth one is a name
	object, is, name := false, false, ""
	for first := true; ; first = false {
		part.N = fitMost
		token, err := d.Token()
		if err == io.EOF && part.N > 0 && !first && depth == 0 {
			return is
		}
		if err != nil || !first && depth == 0 {
			return true
		}
		object = object || first && token == json.Delim('{')
		switch x := token.(type) {
		case json.Delim:
			if x == '{' || x == '[' {
				depth++
			} else {
				depth--
			}
			key = depth == 1
			continue
		case string:
			if depth == 1 && key {
				name, key = x, false
				continue
			}
			is = is || object && depth == 1 && strings.EqualFold(name, "schema") && x == fitSchema
		}
		key = depth == 1
	}
}

func readFit(b []byte) fit {
	var x struct {
		Schema string      `json:"schema"`
		N      json.Number `json:"n"`
		Terms  []struct {
			Name     string      `json:"name"`
			Estimate json.Number `json:"estimate"`
			SE       json.Number `json:"se"`
		} `json:"terms"`
	}
	if _, err := contrast.DecodeUnique(b, &x); err != nil {
		return fit{unread: true}
	}
	out := fit{n: x.N.String(), terms: map[string][]estimate{}}
	for _, t := range x.Terms {
		out.terms[t.Name] = append(out.terms[t.Name], estimate{t.Estimate.String(), t.SE.String()})
	}
	return out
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
