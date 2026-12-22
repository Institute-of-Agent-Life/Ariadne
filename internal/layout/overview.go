package layout

import (
	"encoding/json"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// Reader reads one study in the same way as the pages of that study do.
type Reader interface {
	Sessions
	// Work returns the job events of the study's tasks, oldest first.
	Work(Study) ([]jobs.Event, error)
}

type Progress struct {
	Study Study  `json:"study"`
	Label string `json:"label"`
	// Place is where the study would open, null before the first visit.
	Place            *session.Place `json:"place"`
	Unread           int            `json:"unread"`
	Running          int            `json:"running"`
	PendingDecisions int            `json:"pending_decisions"`
}

// Summary names only studies whose evidence could be checked just now.
type Summary struct {
	Studies     []Progress `json:"studies"`
	Unavailable int        `json:"unavailable"`
}

// Overview takes the runs as lineage.Open just verified them. Known adds the
// studies that the workspace remembers, since a damaged archive no longer
// says which study it belongs to.
func Overview(runs []*lineage.Run, known []Study, r Reader) Summary {
	out := Summary{Studies: []Progress{}}
	var sound []*lineage.Run
	studies := slices.Clone(known)
	lost := false
	for _, run := range runs {
		if run.Eligibility.OK() {
			sound = append(sound, run)
		}
		if d := run.Declaration; d != nil {
			studies = append(studies, Study{d.Study.ID, d.Synthetic})
		}
		lost = lost || !run.Eligibility.Archive.OK
	}
	tree := lineage.BuildTree(sound)
	seen := map[Study]bool{}
	unsound := 0
	for _, study := range studies {
		if seen[study] {
			continue
		}
		seen[study] = true
		i := slices.IndexFunc(tree.Studies, func(e lineage.StudyEntry) bool { return e.ID == study.ID && e.Synthetic == study.Synthetic })
		if i < 0 {
			unsound++
		} else if p, ok := progress(study, tree.Studies[i], r); ok {
			out.Studies = append(out.Studies, p)
		} else {
			out.Unavailable++
		}
	}
	// A damaged archive that no unreadable study accounts for counts once.
	// More would present one study with several damaged runs as several.
	if lost && unsound == 0 {
		unsound = 1
	}
	out.Unavailable += unsound
	return out
}

// Of all job events only these two groups are news for the researcher.
var (
	results   = []string{"exited", "reused", "blocked"}
	questions = []string{"registered", "waiting", "unverified"}
)

func progress(study Study, entry lineage.StudyEntry, r Reader) (Progress, bool) {
	p := Progress{Study: study, Label: entry.Question}
	site, err := r.Session(study)
	if err != nil {
		return p, false
	}
	events, err := r.Work(study)
	if err != nil {
		return p, false
	}
	if pos := site.Restored.Target.Pos; pos != nil {
		p.Place = &pos.Place
		if !slices.ContainsFunc(entry.Branches, func(b lineage.BranchEntry) bool {
			return b.ID == p.Place.Branch && slices.ContainsFunc(b.Runs, func(run lineage.RunEntry) bool { return run.RunID == p.Place.Run })
		}) {
			return p, false
		}
	}
	// A leave row holds the last job event that the researcher had seen.
	var left int64
	for _, m := range site.Moments {
		if m.Type == "leave" {
			left = *m.EventsSeq
		}
	}
	current := map[string]jobs.Job{}
	for _, e := range events {
		var j jobs.Job
		if e.JobID == "" {
			continue
		}
		if json.Unmarshal(e.Data, &j) != nil {
			return p, false
		}
		if j.ID != e.JobID {
			continue // Not a state of the job.
		}
		current[j.ID] = j
		if e.Seq > left && (slices.Contains(results, e.Type) || undecided(j) && slices.Contains(questions, e.Type)) {
			p.Unread++
		}
	}
	for _, j := range current {
		if undecided(j) {
			p.PendingDecisions++
		} else if j.Waiting == "" && (j.Exec == "intent" || j.Exec == "started") {
			p.Running++
		}
	}
	return p, true
}

// undecided work needs the researcher. A running process that the researcher
// paused does not.
func undecided(j jobs.Job) bool {
	return j.Exec == "unverified" || !j.Terminal() && j.Waiting != "" && !(j.Waiting == "paused" && j.Exec == "started")
}
