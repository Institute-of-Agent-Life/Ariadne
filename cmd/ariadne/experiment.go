package main

import "flag"

var experimentActions = map[string]action{
	"draft":   listOr("experiments"),
	"show":    experimentShow,
	"sample":  experimentSample,
	"verdict": onOne("experiments", "verdict", study.post),
}

func experimentShow(flags *flag.FlagSet) func(study) (any, error) {
	id := flags.String("id", "", "草案编号")
	version := flags.String("version", "", "草案版本，默认最新")
	return func(s study) (any, error) { return s.get("experiments", "id", *id, "version", *version) }
}

// experimentSample records how many people the researcher will recruit. Nothing
// fills this in.
func experimentSample(flags *flag.FlagSet) func(study) (any, error) {
	id := flags.String("id", "", "草案编号")
	n := flags.Int("n", 0, "研究者决定的样本量")
	base := flags.Int("base", 0, "所依据的草案版本")
	reason := flags.String("reason", "", "理由")
	return func(s study) (any, error) {
		return s.post("experiments/"+*id+"/sample", map[string]any{"base_version": *base, "n": *n, "reason": *reason})
	}
}
