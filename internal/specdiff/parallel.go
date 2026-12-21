package specdiff

import (
	"math"
	"reflect"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

func Inference(runs, workspace string, q InferenceRequest) (*InferenceTable, error) {
	if len(q.Runs) < 2 {
		return nil, fail("not_inference_only", "request.runs")
	}
	xs, e := load(runs, workspace, q.Runs)
	if e != nil {
		return nil, e
	}
	h, e := header(InferenceSchema, q, q.Tolerance, xs)
	if e != nil {
		return nil, e
	}
	a := xs[0]
	table := &InferenceTable{Header: h}
	var width float64
	for i, x := range xs {
		if err := invalidRun(x); err != nil {
			return nil, err
		}
		stats := x.model.Report.Inference
		w := stats.CI[1] - stats.CI[0]
		if i == 0 {
			width = w
		} else {
			diff := append(prerequisites(a, x, false), switches(a, x, "--vcov")...)
			if !slices.Equal(a.model.Keys, x.model.Keys) {
				diff = append(diff, "sample.keys")
			}
			if math.Abs(stats.Estimate-a.model.Report.Inference.Estimate) > h.Tolerance.EstimateAbs {
				diff = append(diff, "inference.estimate")
			}
			if len(diff) > 0 {
				return nil, fail("not_inference_only", diff...)
			}
		}
		table.Rows = append(table.Rows, InferenceRow{x.Run, stats, w - width})
	}
	return table, nil
}

func Engines(runs, workspace string, q EnginesRequest) (*EnginesTable, error) {
	xs, e := load(runs, workspace, []string{q.A, q.B})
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
		if e := invalidRun(x); e != nil {
			return nil, e
		}
		if x.model.Flags["--joint"] != "" {
			return nil, fail("precondition", "argv.--joint")
		}
		for _, hash := range x.engineFiles() {
			if hash == "" {
				return nil, fail("precondition", "engine.files")
			}
		}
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
	check("輸入原始行", a.rows, b.rows)
	check("樣本鍵集合", a.model.Keys, b.model.Keys)
	check("權重", l.Weights, r.Weights)
	check("公式", l.Formula, r.Formula)
	if t.FirstDivergence != "" {
		t.Status = "not_comparable"
	} else if math.Abs(l.Inference.Estimate-r.Inference.Estimate) > h.Tolerance.EstimateAbs || math.Abs(l.Inference.SE-r.Inference.SE) > h.Tolerance.SEAbs {
		t.Status = "diverged"
	}
	check("缺失策略", l.Engine.Missing, r.Engine.Missing)
	check("預設參數", l.Engine.Defaults, r.Engine.Defaults)
	check("演算法", l.Engine.Algorithm, r.Engine.Algorithm)
	check("版本", l.Engine.Version, r.Engine.Version)
	check("精度", l.Engine.Precision, r.Engine.Precision)
	return t, nil
}
