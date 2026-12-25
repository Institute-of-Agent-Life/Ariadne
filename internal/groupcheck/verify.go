package groupcheck

import (
	"errors"
	"io"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/studydecl"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust"
)

// Estimand is the question that a coefficient answers.
type Estimand struct {
	Outcome string `json:"outcome"`
	Term    string `json:"term"`
}

// Metric says what the numbers of a check measure. Two checks can be compared only
// when all of it is the same. The data may differ.
type Metric struct {
	Name             string   `json:"name"`
	DefinitionSHA256 string   `json:"definition_sha256"`
	Estimand         Estimand `json:"estimand"`
	SettingsSHA256   string   `json:"settings_sha256"`
	Level            float64  `json:"level"`
}

// Flips are the refits that turn the result around. One that was not estimated is
// not among them, which is not the same as false.
type Flips struct {
	LeaveOneOut map[string]bool `json:"leave_one_out"`
	CleanSwap   map[string]bool `json:"clean_swap"`
	Joint       map[string]bool `json:"joint"`
}

// Check is a group check that holds. Its numbers are a diagnosis: they change
// neither the mainline nor any proposal.
type Check struct {
	Run       string `json:"run"`
	RunSHA256 string `json:"run_sha256"`
	Report    Report `json:"report"`
	Flips     Flips  `json:"flips"`
	// JointOnly are the groups that turn the result around although none of their
	// products does so alone. For the Undetermined ones nobody can tell.
	JointOnly    []string `json:"joint_only"`
	Undetermined []string `json:"undetermined"`
	Metric       Metric   `json:"metric"`
	MetricSHA256 string   `json:"metric_sha256"`

	products map[string]map[string]string // the table of the run
}

// sample is the sample of a run, with the product that each key belongs to. The
// table of candidates decides that, and not the frame of the script.
type sample struct {
	keys  []string
	of    map[string]string // of every candidate
	count map[string]int
}

func (s *sample) without(products ...string) []string {
	return slices.DeleteFunc(slices.Clone(s.keys), func(k string) bool { return slices.Contains(products, s.of[k]) })
}

func (s *sample) products() []string { return sorted(s.count) }

func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// Verify holds the group check of a run against the archive of that very run, and
// says what turns the result around. The result shows estimates.
func Verify(runs, workspace string, study refs.Study, run, sha256 string) (*Check, error) {
	v, err := trust.Open(runs, workspace, study, run, sha256)
	if err != nil {
		return nil, err
	}
	defer v.Close()
	m, err := estmodel.Check(v)
	if err != nil {
		return nil, err
	}
	if m.GroupCheck == nil {
		return nil, &Refusal{"not_a_group_check", []string{run}, "这次运行没有做群体检查"}
	}
	if !reflect.DeepEqual(m.Expected, m.Declaration.Base) {
		return nil, mismatch("settings")
	}
	raw, err := estmodel.File(v, "output", output)
	if err != nil {
		return nil, err
	}
	r, err := parse(raw)
	if err != nil {
		return nil, err
	}
	c := &Check{Run: run, RunSHA256: sha256, Report: *r}
	s, err := c.read(v, m)
	if err != nil {
		return nil, err
	}
	if err = c.base(v, m, s); err != nil {
		return nil, err
	}
	if at := c.variation(s); at != "" {
		return nil, mismatch("effective_variation" + at)
	}
	if at := c.leaveOneOut(m.GroupCheck, s); at != "" {
		return nil, mismatch("leave_one_out" + at)
	}
	if at := c.cleanSwap(v, m.GroupCheck, s); at != "" {
		return nil, mismatch("clean_swap" + at)
	}
	if at := c.joint(m.GroupCheck, s); at != "" {
		return nil, mismatch(at)
	}
	c.judge()
	settings, err := refs.Digest(m.Expected)
	if err != nil {
		return nil, err
	}
	c.Metric = Metric{r.Name, r.DefinitionSHA256, Estimand{m.Expected.Outcome, r.Term}, settings, *r.Level}
	c.MetricSHA256, err = refs.Digest(c.Metric)
	return c, err
}

// table reads a CSV file that a run took in, by one of its columns.
func table(v *baseline.VerifiedRun, name, key string) (map[string]map[string]string, error) {
	if _, err := estmodel.File(v, "input", name); err != nil {
		return nil, err
	}
	in, err := v.CSV("evidence/files/" + name)
	if err != nil || in == nil {
		return nil, errors.Join(mismatch(name), err)
	}
	head, err := in.Read()
	if err != nil || !slices.Contains(head, key) {
		return nil, mismatch(name + "." + key)
	}
	out := map[string]map[string]string{}
	for {
		line, err := in.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil || len(line) != len(head) {
			return nil, mismatch(name)
		}
		row := map[string]string{}
		for i, column := range head {
			row[column] = line[i]
		}
		if row[key] == "" || out[row[key]] != nil {
			return nil, mismatch(name + "." + key + "." + row[key])
		}
		out[row[key]] = row
	}
}

func (c *Check) read(v *baseline.VerifiedRun, m *estmodel.Model) (*sample, error) {
	raw, err := estmodel.File(v, "support", "audit.json")
	if err != nil {
		return nil, err
	}
	d, err := studydecl.Audit(raw)
	if err != nil {
		return nil, mismatch("audit.json")
	}
	candidates, err := table(v, d.Candidates.Table, d.Candidates.Key)
	if err != nil {
		return nil, err
	}
	if c.products, err = table(v, m.Declaration.Products.Table, m.Declaration.Products.Key); err != nil {
		return nil, err
	}
	if _, err = trust.ReadFrame(v, m); err != nil {
		return nil, errors.Join(mismatch(d.Frame.File), err)
	}
	s := &sample{m.Keys, map[string]string{}, map[string]int{}}
	for key, row := range candidates {
		s.of[key] = row[d.Candidates.Entity]
	}
	for _, key := range s.keys {
		product := s.of[key]
		if c.products[product] == nil {
			return nil, mismatch(d.Frame.File + "." + key)
		}
		s.count[product]++
	}
	return s, nil
}

// base compares the check with the report of the model, by the tolerance of the run.
func (c *Check) base(v *baseline.VerifiedRun, m *estmodel.Model, s *sample) error {
	r, b, inf := c.Report, c.Report.Base, m.Report.Inference
	same := func(x *float64, reported, tolerance string) bool {
		if x == nil {
			return false
		}
		ok, err := baseline.WithinTolerance(strconv.FormatFloat(*x, 'g', -1, 64), reported, tolerance)
		return err == nil && ok
	}
	level, _ := inf.Level.Float64()
	near, se := v.Manifest.Tolerance.EstimateAbs, v.Manifest.Tolerance.SEAbs
	for _, x := range []struct {
		field string
		ok    bool
	}{
		{"schema", r.Schema == "ariadne.groupcheck/v1"},
		{"name", r.Name == m.GroupCheck.Name},
		{"definition_sha256", r.DefinitionSHA256 == m.GroupCheck.SHA256},
		{"term", r.Term == m.Report.Term},
		{"level", r.Level != nil && *r.Level == level},
		{"base.estimate", same(b.Estimate, inf.Estimate.String(), near)},
		{"base.se", same(b.SE, inf.SE.String(), se)},
		{"base.ci", len(b.CI) == 2 && len(inf.CI) == 2 && same(b.CI[0], inf.CI[0].String(), near) && same(b.CI[1], inf.CI[1].String(), near)},
		{"base.n", b.N == m.Report.N},
		{"base.sample_sha256", b.SampleSHA256 == digest(s.keys)},
	} {
		if !x.ok {
			return mismatch(x.field)
		}
	}
	return nil
}

// exactly returns the first product that only one of the two sides has.
func exactly[V any](products []string, items map[string]V) string {
	for _, p := range products {
		if _, ok := items[p]; !ok {
			return "." + p
		}
	}
	for _, p := range sorted(items) {
		if !slices.Contains(products, p) {
			return "." + p
		}
	}
	return ""
}

func (c *Check) variation(s *sample) string {
	x := c.Report.EffectiveVariation
	switch {
	case x.Method != "fwl":
		return ".method"
	case x.Denominator == nil || *x.Denominator < 0:
		return ".denominator"
	case x.Status != Estimated && x.Status != NotEstimable || (x.Status == NotEstimable) != (*x.Denominator == 0):
		return ".status"
	}
	if at := exactly(s.products(), x.Products); at != "" {
		return at
	}
	total := 0.0
	for _, name := range s.products() {
		p := x.Products[name]
		switch {
		case p.N == nil || *p.N != s.count[name]:
			return "." + name + ".n"
		case p.Sum == nil || *p.Sum < 0:
			return "." + name + ".sum"
		case (p.Share == nil) != (x.Status == NotEstimable) || p.Share != nil && (*p.Share < 0 || *p.Share > 1 || !near(*p.Share, *p.Sum / *x.Denominator)):
			return "." + name + ".share"
		}
		total += *p.Sum
	}
	if !near(total, *x.Denominator) {
		return ".denominator"
	}
	return ""
}

func (c *Check) leaveOneOut(d *estmodel.GroupCheck, s *sample) string {
	if at := exactly(s.products(), c.Report.LeaveOneOut); at != "" {
		return at
	}
	for _, name := range s.products() {
		r := c.Report.LeaveOneOut[name]
		if d.Loo.Asks(name) == (r.Status == NotEstimated) {
			return "." + name + ".status"
		}
		if r.Status == NotEstimated && r.Reason != "not_requested" {
			return "." + name + ".reason"
		}
		if at := r.valid(c.Report.Base, len(s.keys)-s.count[name], digest(s.without(name))); at != "" {
			return "." + name + at
		}
	}
	return ""
}

func (c *Check) cleanSwap(v *baseline.VerifiedRun, d *estmodel.GroupCheck, s *sample) string {
	x := c.Report.CleanSwap
	if x == nil || d.Clean == nil {
		if (x == nil) == (d.Clean == nil) {
			return ""
		}
		return "."
	}
	if x.Swap != *d.Clean || !lever(v, x.Swap) {
		return ".lever"
	}
	if x.Status != Estimated {
		switch {
		case x.Status != NotEstimated && x.Status != Failed:
			return ".status"
		case strings.TrimSpace(x.Reason) == "":
			return ".reason"
		case len(x.Products) > 0:
			return ".products"
		}
		return ""
	}
	if x.Reason != "" {
		return ".reason"
	}
	if at := exactly(s.products(), x.Products); at != "" {
		return at
	}
	for _, name := range s.products() {
		if at := x.Products[name].valid(v, c.Report.Base, name, s); at != "" {
			return "." + name + at
		}
	}
	return ""
}

func lever(v *baseline.VerifiedRun, swap estmodel.Swap) bool {
	var l branch.Levers
	raw, err := estmodel.File(v, "support", "levers.json")
	if err != nil {
		return false
	}
	if _, err = contrast.DecodeUnique(raw, &l); err != nil || l.Schema != "ariadne.levers/v1" {
		return false
	}
	return slices.ContainsFunc(l.Levers, func(x branch.Lever) bool {
		_, ok := x.Values[swap.Value]
		return x.ID == swap.Lever && ok
	})
}

// valid also reads the keys of the refit. Another cleaning can add or drop rows of
// the product, but none of the others.
func (r Cleaned) valid(v *baseline.VerifiedRun, base Base, product string, s *sample) string {
	if r.Status != Estimated {
		switch {
		case r.Status != Failed:
			return ".status"
		case r.Keys != "":
			return ".keys"
		case r.UnitsChanged != nil:
			return ".units_changed"
		}
		return r.Refit.valid(base, 0, "")
	}
	if r.Keys != "out/groupcheck/clean-"+product+".keys" {
		return ".keys"
	}
	raw, err := estmodel.File(v, "output", r.Keys)
	if err != nil {
		return ".keys"
	}
	keys := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	others := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return s.of[k] == product })
	if !slices.IsSorted(keys) || len(slices.Compact(slices.Clone(keys))) != len(keys) || !slices.Equal(others, s.without(product)) {
		return ".keys"
	}
	if at := r.Refit.valid(base, len(keys), digest(keys)); at != "" {
		return at
	}
	if r.UnitsChanged == nil || *r.UnitsChanged < 0 {
		return ".units_changed"
	}
	return ""
}

// members lists the products of a group, whether or not they are in the sample.
func (c *Check) members(b estmodel.Basis) ([]string, bool) {
	if b.Researcher != nil {
		return slices.Sorted(slices.Values(b.Researcher.Products)), true
	}
	out := []string{}
	for _, name := range sorted(c.products) {
		value, ok := c.products[name][b.Field]
		if !ok {
			return nil, false
		}
		if value == b.Value {
			out = append(out, name)
		}
	}
	return out, true
}

func (c *Check) joint(d *estmodel.GroupCheck, s *sample) string {
	same := func(got, want []string) bool {
		return got != nil && slices.Equal(slices.Sorted(slices.Values(got)), want)
	}
	most := min(d.Limit, len(d.Joint))
	for i, g := range d.Joint {
		all, ok := c.members(g.Basis)
		if i >= most {
			at := "not_run." + g.ID
			if !ok || i-most >= len(c.Report.NotRun) {
				return at
			}
			x := c.Report.NotRun[i-most]
			switch {
			case x.ID != g.ID:
				return at
			case !same(x.Products, all):
				return at + ".products"
			case x.Reason != "joint_limit":
				return at + ".reason"
			}
			continue
		}
		at := "joint." + g.ID
		if !ok || i >= len(c.Report.Joint) || c.Report.Joint[i].ID != g.ID {
			return at
		}
		x := c.Report.Joint[i]
		in := func(p string) bool { return s.count[p] > 0 }
		present := slices.DeleteFunc(slices.Clone(all), func(p string) bool { return !in(p) })
		left := s.without(present...)
		switch {
		case !reflect.DeepEqual(x.Basis, g.Basis):
			return at + ".basis"
		case !same(x.Members, present):
			return at + ".members"
		case !same(x.MembersAbsent, slices.DeleteFunc(slices.Clone(all), in)):
			return at + ".members_absent"
		case x.Status == NotEstimated:
			return at + ".status"
		}
		if bad := x.Refit.valid(c.Report.Base, len(left), digest(left)); bad != "" {
			return at + bad
		}
	}
	if len(c.Report.Joint) != most {
		return "joint"
	}
	if len(c.Report.NotRun) != len(d.Joint)-most {
		return "not_run"
	}
	return ""
}

func (c *Check) judge() {
	r := c.Report
	c.Flips = Flips{map[string]bool{}, map[string]bool{}, map[string]bool{}}
	c.JointOnly, c.Undetermined = []string{}, []string{}
	mark := func(to map[string]bool, name string, x Refit) {
		if x.Status == Estimated {
			to[name] = x.flips(r.Base)
		}
	}
	for name, x := range r.LeaveOneOut {
		mark(c.Flips.LeaveOneOut, name, x)
	}
	if r.CleanSwap != nil {
		for name, x := range r.CleanSwap.Products {
			mark(c.Flips.CleanSwap, name, x.Refit)
		}
	}
	for _, g := range r.Joint {
		mark(c.Flips.Joint, g.ID, g.Refit)
		alone, known := false, g.Status == Estimated
		for _, p := range g.Members {
			flip, ok := c.Flips.LeaveOneOut[p]
			alone, known = alone || flip, known && ok
		}
		if !known {
			c.Undetermined = append(c.Undetermined, g.ID)
		} else if c.Flips.Joint[g.ID] && !alone {
			c.JointOnly = append(c.JointOnly, g.ID)
		}
	}
}
