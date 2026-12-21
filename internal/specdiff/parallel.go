package specdiff

import (
	"maps"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

func Inference(runs, workspace string, q InferenceRequest) (*InferenceTable, error) {
	if len(q.Runs) < 2 {
		return nil, fail("not_inference_only", "request.runs")
	}
	xs, e := load(runs, workspace, q.Runs, InferenceSchema)
	if e != nil {
		return nil, e
	}
	h, e := header(InferenceSchema, q, q.Tolerance, xs)
	if e != nil {
		return nil, e
	}
	valid := 0
	for i, x := range xs {
		if x.Status == OK {
			valid++
		}
		for _, other := range xs[:i] {
			diff := append(prerequisites(other, x, false), switches(other, x, "--vcov")...)
			if x.Status == OK && other.Status == OK {
				if !slices.Equal(other.model.Keys, x.model.Keys) {
					diff = append(diff, "sample.keys")
				}
				if !within(other.model.Report.Inference.Level, x.model.Report.Inference.Level, "0") {
					diff = append(diff, "inference.level")
				}
				if !within(other.model.Report.Inference.Estimate, x.model.Report.Inference.Estimate, h.Tolerance.EstimateAbs) {
					diff = append(diff, "inference.estimate")
				}
			}
			if len(diff) > 0 {
				return nil, fail("not_inference_only", append([]string{other.Run, x.Run}, diff...)...)
			}
		}
	}
	if e := sampleMismatch(xs); e != nil {
		return nil, e
	}
	table := &InferenceTable{Header: h}
	var first *float64
	for _, x := range xs {
		row := InferenceRow{Run: x.Run, Status: x.Status}
		if x.Status != OK {
			row.Reason = "model_mismatch"
			if !x.modelFailed {
				row.Reason = "audit_failed"
			}
		} else {
			row.Statistics = &x.model.Report.Inference
			if valid >= 2 {
				hi, _ := row.CI[1].Float64()
				lo, _ := row.CI[0].Float64()
				w := hi - lo
				if first == nil {
					first = &w
				}
				delta := w - *first
				row.WidthChange = &delta
			}
		}
		table.Rows = append(table.Rows, row)
	}
	return table, nil
}

func Engines(runs, workspace string, q EnginesRequest) (*EnginesTable, error) {
	xs, e := load(runs, workspace, []string{q.A, q.B}, EnginesSchema)
	if e != nil {
		return nil, e
	}
	h, e := header(EnginesSchema, q, q.Tolerance, xs)
	if e != nil {
		return nil, e
	}
	a, b := xs[0], xs[1]
	diff := prerequisites(a, b, true)
	if !reflect.DeepEqual(a.model.Expected.Inference, b.model.Expected.Inference) {
		diff = append(diff, "inference")
	}
	if a.model.Expected.Engine == b.model.Expected.Engine {
		diff = append(diff, "engine")
	}
	for _, k := range changed(a, b) {
		if !slices.Contains([]string{"--sample", "--spec", "--products", "--engine"}, k) {
			diff = append(diff, "argv."+k)
		}
	}
	if len(diff) > 0 {
		return nil, fail("precondition", diff...)
	}
	for _, x := range xs {
		if x.model.Flags["--joint"] != "" {
			return nil, fail("precondition", "argv.--joint")
		}
		for _, hash := range x.engineFiles() {
			if hash == "" {
				return nil, fail("precondition", "engine.files")
			}
		}
	}
	if e := sampleMismatch(xs); e != nil {
		return nil, e
	}
	if a.Status != OK || b.Status != OK {
		return &EnginesTable{Header: h, Status: "invalid", Files: []map[string]string{a.engineFiles(), b.engineFiles()}}, nil
	}
	l, r := a.model.Report, b.model.Report
	t := &EnginesTable{Header: h, Files: []map[string]string{a.engineFiles(), b.engineFiles()}, Results: []estmodel.Report{l, r}, Status: "agree"}
	check := func(id string, u, v any) {
		status := "same"
		if !reflect.DeepEqual(u, v) {
			status = "differs"
			if t.FirstDivergence == "" {
				t.FirstDivergence = id
			}
		}
		t.Checks = append(t.Checks, EngineCheck{id, status, u, v})
	}
	// Row registration is descriptive. Only file identities determine equality.
	inputs := EngineCheck{ID: "輸入原始行", Status: "same", A: a.rows, B: b.rows}
	if !maps.Equal(a.files["input"], b.files["input"]) {
		inputs.Status = "differs"
		t.FirstDivergence = inputs.ID
	}
	t.Checks = append(t.Checks, inputs)
	check("樣本鍵集合", a.model.Keys, b.model.Keys)
	check("權重", l.Weights, r.Weights)
	check("公式", l.Formula, r.Formula)
	if t.FirstDivergence != "" {
		t.Status = "not_comparable"
	} else if !within(l.Inference.Estimate, r.Inference.Estimate, h.Tolerance.EstimateAbs) || !within(l.Inference.SE, r.Inference.SE, h.Tolerance.SEAbs) {
		t.Status = "diverged"
	}
	check("缺失策略", l.Engine.Missing, r.Engine.Missing)
	check("預設參數", l.Engine.Defaults, r.Engine.Defaults)
	check("演算法", l.Engine.Algorithm, r.Engine.Algorithm)
	check("版本", l.Engine.Version, r.Engine.Version)
	check("精度", l.Engine.Precision, r.Engine.Precision)
	return t, nil
}
