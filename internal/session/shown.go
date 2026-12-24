package session

import (
	"slices"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Before an estimate is given to the researcher, the log says so. That can only
// tell which came first, a rule or its result, from the event on that says when
// the log began to do this.
const (
	CoverageStarted = "coverage_started"
	ResultShown     = "result_shown"
)

// Surfaces are the places where the researcher sees an estimate.
var Surfaces = []string{"tree", "coefficient", "contrast", "sweep", "bound_map", "task", "command"}

// Shown names the run of a result. A synthetic study and a real one of the same
// name have one log, so each event says which of them it is about.
type Shown struct {
	Synthetic bool   `json:"synthetic"`
	Run       string `json:"run,omitempty"`
	RunSHA256 string `json:"run_sha256,omitempty"`
	// Older says that there were runs before the coverage started.
	Older bool `json:"older,omitempty"`
}

func (x *Shown) valid(kind, surface string) bool {
	if x == nil {
		return false
	}
	if kind == CoverageStarted {
		return x.Run == "" && x.RunSHA256 == "" && surface == ""
	}
	return fs.ID(x.Run) && digestPattern.MatchString(x.RunSHA256) && !x.Older && slices.Contains(Surfaces, surface)
}
