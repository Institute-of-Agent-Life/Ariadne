package main

import (
	"flag"
	"fmt"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
)

var modelActions = map[string]action{
	"construct": listOr("dictionary/constructs"),
	"measure":   listOr("dictionary/measures"),
	"create":    listOr("models"),
	"show":      modelShow,
	"equations": modelEquations,
	"project":   modelProject,
	"preview":   onOne("models", "preview", study.ask),
	"apply":     onOne("models", "apply", study.post),
	"links":     modelLinks,
	"match":     modelMatch,
	"fork":      listOr("forks"),
}

// versioned names a model and maybe one of its versions.
func versioned(flags *flag.FlagSet, read func(s study, id, version string) (any, error)) func(study) (any, error) {
	id := flags.String("id", "", "模型编号")
	version := flags.String("version", "", "模型版本，默认最新")
	return func(s study) (any, error) { return read(s, *id, *version) }
}

func modelShow(flags *flag.FlagSet) func(study) (any, error) {
	return versioned(flags, func(s study, id, version string) (any, error) {
		return s.get("models/"+id, "version", version)
	})
}

func modelEquations(flags *flag.FlagSet) func(study) (any, error) {
	return versioned(flags, func(s study, id, version string) (any, error) {
		return s.get("models/"+id+"/equations", "version", version)
	})
}

// modelProject draws a model as the theory map of a run.
func modelProject(flags *flag.FlagSet) func(study) (any, error) {
	return versioned(flags, func(s study, id, version string) (any, error) {
		m, e := s.model(id, version)
		return map[string]any{"ref": m.Ref, "theory": m.Theory}, e
	})
}

func modelLinks(flags *flag.FlagSet) func(study) (any, error) {
	id := flags.String("id", "", "模型编号")
	in := flags.String("in", "", "关联的 JSON 文件；不给则列出")
	return func(s study) (any, error) {
		if *in == "" {
			return s.get("models/" + *id + "/links")
		}
		q, e := body(*in)
		if e != nil {
			return nil, e
		}
		return s.post("models/"+*id+"/links", q)
	}
}

// modelMatch compares an equation with a run, and registers nothing.
func modelMatch(flags *flag.FlagSet) func(study) (any, error) {
	run := flags.String("run", "", "运行编号")
	equation := flags.String("equation", "", "方程的结果变量")
	return versioned(flags, func(s study, id, version string) (any, error) {
		m, e := s.model(id, version)
		if e != nil {
			return nil, e
		}
		x, e := s.Shown.Archived(*run)
		if e != nil {
			return nil, e
		}
		return s.Models.Match(s.Study, m.Ref, *equation, refs.Ref{Study: x.Study, Kind: "run", ID: x.Run, SHA256: x.SHA256})
	})
}

func (s study) model(id, version string) (m serve.ModelView, e error) {
	n := 0
	if version != "" {
		if _, e = fmt.Sscan(version, &n); e != nil || n < 1 {
			return m, refs.ErrInvalid
		}
	}
	return s.Model(s.Study, id, n)
}
