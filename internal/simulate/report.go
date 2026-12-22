package simulate

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	vfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Terms is the report on the terms besides the main one, which has a report of
// its own. Converged says whether every model could be fitted, and Flags are the
// warnings of the script.
type Terms struct {
	Schema    string         `json:"schema"`
	Converged *bool          `json:"converged"`
	Flags     []string       `json:"flags"`
	Terms     []TermEstimate `json:"terms"`
}

// TermEstimate has a positive number as DF, or the word "normal". The values stay
// as they were written, since a decoder also takes a text for a number.
type TermEstimate struct {
	Term     string            `json:"term"`
	Estimate json.RawMessage   `json:"estimate"`
	SE       json.RawMessage   `json:"se"`
	DF       json.RawMessage   `json:"df"`
	Level    json.RawMessage   `json:"level"`
	CI       []json.RawMessage `json:"ci"`
}

const termsSchema = "ariadne.model-terms/v1"

// read turns the archive of a replicate into its outcome. An error means that the
// replicate says nothing about the script, so it does not count.
func (x *setup) read(dir string, out *Rep) error {
	out.Flags, out.Terms = []string{}, []Term{}
	large, err := oversized(dir)
	if err != nil {
		return err
	}
	if large {
		out.Outcome, out.Class = NoEstimate, "output_size"
		return nil
	}
	v, err := baseline.OpenSimulated(dir)
	if err != nil {
		return err
	}
	defer v.Close()
	r := v.Record
	if len(r.OriginalsUnchanged)+len(r.EvidenceChanged) > 0 {
		return errors.New("模拟运行期间输入或固定证据被改动")
	}
	switch r.Status {
	case "timed_out":
		out.Outcome, out.Class = TimedOut, TimedOut
	case "failed":
		out.Outcome = Failed
		out.Class, err = class(v)
	case "succeeded":
		problem := x.estimates(v, out)
		out.Outcome = Estimated
		if problem != "" {
			out.Outcome, out.Class, out.Terms = NoEstimate, problem, []Term{}
		}
	default:
		err = fmt.Errorf("模拟运行没有启动：%s", r.Status)
		if r.Refusal != nil {
			err = fmt.Errorf("%w，%s %s", err, r.Refusal.Reason, strings.Join(r.Refusal.Paths, "、"))
		}
	}
	return err
}

// class names the error of a failed run: the word before the colon on the last
// line that the failing command wrote, or else its exit code.
func class(v *baseline.VerifiedRun) (string, error) {
	for _, step := range v.Record.Steps {
		for _, stage := range step.Stages {
			if stage.ExitCode == nil && stage.Error != "" {
				return "", errors.New("模拟命令无法启动：" + stage.Error)
			}
			if stage.ExitCode == nil || *stage.ExitCode == 0 {
				continue
			}
			if *stage.ExitCode < 0 {
				return "signal", nil
			}
			b, err := v.Evidence(stage.Stderr)
			if err != nil {
				return "", err
			}
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			if name, _, ok := strings.Cut(lines[len(lines)-1], ":"); ok && className.MatchString(name) {
				return name, nil
			}
			return fmt.Sprintf("exit_%d", *stage.ExitCode), nil
		}
	}
	return "incomplete", nil
}

// estimates reads the main term and then the others, and names the first thing
// that is missing or unclear.
func (x *setup) estimates(v *baseline.VerifiedRun, out *Rep) string {
	others, problem := x.report(v, out)
	main, err := model(v)
	if err != nil {
		var e *estmodel.Error
		if errors.As(err, &e) {
			return strings.Join(e.Fields, ",")
		}
		return "report"
	}
	if problem != "" {
		return problem
	}
	inf := main.Inference
	first := TermEstimate{Term: main.Term, Estimate: json.RawMessage(inf.Estimate), SE: json.RawMessage(inf.SE), DF: json.RawMessage(inf.DF), Level: json.RawMessage(inf.Level)}
	if inf.DF == "" {
		first.DF = json.RawMessage(`"normal"`)
	}
	for _, n := range inf.CI {
		first.CI = append(first.CI, json.RawMessage(n))
	}
	seen := []string{}
	for _, e := range append([]TermEstimate{first}, others...) {
		t, problem := x.usable(e)
		if problem == "" && slices.Contains(seen, t.Term) {
			problem = "repeated"
		}
		if problem != "" {
			return "terms." + problem
		}
		seen = append(seen, t.Term)
		if t.Term == main.Term || slices.Contains(x.others(), t.Term) {
			out.Terms = append(out.Terms, t)
		}
	}
	if len(out.Terms) != 1+len(x.others()) {
		return "terms.missing"
	}
	return ""
}

// report reads the file with the other terms. Its flags count even when the
// estimates cannot be used.
func (x *setup) report(v *baseline.VerifiedRun, out *Rep) ([]TermEstimate, string) {
	if x.terms == "" {
		return nil, ""
	}
	b, err := estmodel.File(v, "output", x.terms)
	var r Terms
	if err != nil || vfs.Decode(b, &r) != nil || r.Schema != termsSchema || r.Flags == nil || r.Terms == nil || len(r.Terms) > maxNames || len(r.Flags) > maxNames {
		return nil, "terms"
	}
	for _, f := range r.Flags {
		if !clear(f) {
			return nil, "terms.flags"
		}
	}
	out.Flags = r.Flags
	if r.Converged == nil {
		return nil, "terms.converged"
	}
	if !*r.Converged {
		return nil, "not_converged"
	}
	return r.Terms, ""
}

// usable checks one estimate. Nothing unclear is taken for a number.
func (x *setup) usable(e TermEstimate) (Term, string) {
	t := Term{Term: e.Term}
	if !clear(e.Term) {
		return t, "term"
	}
	var ok bool
	if t.Estimate, ok = number(json.Number(e.Estimate), finite); !ok {
		return t, "estimate"
	}
	if t.SE, ok = number(json.Number(e.SE), func(v float64) bool { return v > 0 && finite(v) }); !ok {
		return t, "se"
	}
	if string(e.DF) != `"normal"` {
		df, ok := number(json.Number(e.DF), func(v float64) bool { return v > 0 && finite(v) })
		if !ok {
			return t, "df"
		}
		t.DF = &df
	}
	if level, ok := number(json.Number(e.Level), finite); !ok || level != x.level {
		return t, "level"
	}
	if len(e.CI) != 2 {
		return t, "ci"
	}
	for i := range t.CI {
		if t.CI[i], ok = number(json.Number(e.CI[i]), finite); !ok {
			return t, "ci"
		}
	}
	if !(t.CI[0] <= t.Estimate && t.Estimate <= t.CI[1]) {
		return t, "ci"
	}
	return t, ""
}

// model reads the main report. The reader of model reports knows no normal
// distribution instead of degrees of freedom. When that is all it objects to, the
// rest is compared here with what the command declares.
func model(v *baseline.VerifiedRun) (estmodel.Report, error) {
	m, err := estmodel.Check(v)
	var e *estmodel.Error
	if err == nil || !errors.As(err, &e) || !slices.Equal(e.Fields, []string{"report.inference.df"}) {
		if m == nil {
			return estmodel.Report{}, err
		}
		return m.Report, err
	}
	b, bad := estmodel.File(v, "output", m.Declaration.Output)
	var raw, tree any
	if bad == nil {
		tree, bad = contrast.DecodeUnique(b, &raw)
	}
	top, _ := tree.(map[string]any)
	inf, _ := top["inference"].(map[string]any)
	if bad != nil || inf["df"] != "normal" {
		return m.Report, err
	}
	delete(inf, "df")
	var r estmodel.Report
	if b, bad = json.Marshal(tree); bad == nil {
		_, bad = contrast.DecodeUnique(b, &r)
	}
	if bad != nil {
		return r, err
	}
	want := m.Expected
	near := func(n json.Number, x baseline.Reading, tolerance string) bool {
		ok, err := baseline.WithinTolerance(n.String(), x.Raw, tolerance)
		return ok && err == nil && x.Reason == ""
	}
	fields := []string{}
	for _, c := range []struct {
		name string
		ok   bool
	}{
		{"schema", r.Schema == "ariadne.model-report/v1"}, {"term", r.Term == v.Manifest.Target.Term}, {"n", r.N == len(m.Keys)},
		{"formula", r.Formula.Outcome == want.Outcome && slices.Equal(r.Formula.Terms, want.Terms) && slices.Equal(r.Formula.FixedEffects, want.FixedEffects)},
		{"weights", reflect.DeepEqual(r.Weights, want.Weights)}, {"sample", r.Sample == want.Sample}, {"products", r.Products == want.Products},
		{"engine", r.Engine.Name == want.Engine}, {"inference.se_type", reflect.DeepEqual(r.Inference.Inference, want.Inference)},
		{"inference.estimate", near(r.Inference.Estimate, v.Estimate, v.Manifest.Tolerance.EstimateAbs)},
		{"inference.se", near(r.Inference.SE, v.SE, v.Manifest.Tolerance.SEAbs)},
	} {
		if !c.ok {
			fields = append(fields, "report."+c.name)
		}
	}
	if len(fields) > 0 {
		return r, &estmodel.Error{Code: e.Code, Fields: fields}
	}
	return r, nil
}
