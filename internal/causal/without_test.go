package causal

import (
	"slices"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
)

// A study that registers no levers still gets to know which specification it lacks.
func TestRerunWithoutLevers(t *testing.T) {
	l := fixture(t)
	l.full(t)
	l.edit(t, "full", "full", func(r *Run) {
		archive, record, e := *r.archive, r.archive.Record, *r.Estimate
		record.Files = slices.DeleteFunc(slices.Clone(record.Files), func(f baseline.FileRecord) bool { return f.Path == "levers.json" })
		archive.Record, e.levers = record, branch.Levers{}
		r.archive, r.Estimate = &archive, &e
	})
	p := l.preview(t, "story", 2, op(t, "remove_moderation", object{"moderation": "w-trust"}))
	if x := p.After[0].Reruns[0]; x.State != SpecGap || len(x.Reasons)+len(x.Options) != 0 {
		t.Fatalf("%+v", x)
	}
}
