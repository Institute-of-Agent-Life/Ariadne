package layout

import (
	"encoding/json"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// Reader reads one study with the checks that the pages of that study make.
// None of it may write, since the overview also covers studies that are not
// open.
type Reader interface {
	Snapshots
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

const jobSchema = "ariadne.job/v1"

// states has the events that carry the whole job. For each it says in which
// execution state the job store writes it, and what the job may wait for then.
// Work that was lost while it waited keeps the reason, also once it is
// resolved and settled.
var (
	none   = []jobs.Wait{""}
	held   = []jobs.Wait{"", "paused"}
	parked = []jobs.Wait{"", "paused", "budget_confirm", "researcher_input"}
	states = map[string]map[string][]jobs.Wait{
		"registered":          {"registered": {"", "researcher_input"}},
		"waiting":             {"registered": {"paused", "budget_confirm"}},
		"budget_confirmed":    {"registered": none},
		"risk_approved":       {"registered": none},
		"researcher_answered": {"registered": none},
		"reserved":            {"reserved": none},
		"intent":              {"intent": none},
		"started":             {"started": none},
		"committed":           {"started": none}, // Only in older logs.
		"paused":              {"started": {"paused"}},
		"resumed":             {"started": none},
		"stop_requested":      {"registered": parked, "reserved": none, "intent": none, "started": held},
		"exited":              {"exited": none},
		"blocked":             {"exited": none},
		"reused":              {"exited": none},
		"abandoned":           {"abandoned": none},
		"unverified":          {"unverified": parked},
		"resolved":            {"exited": parked},
		"settled":             {"exited": parked, "unverified": parked},
	}
)

// notes are the events that do not carry the job. A job event of an unknown
// type may be a state that this version cannot read, so it does not pass as
// a note.
var notes = []string{"task", "taken_over", "handed_back", "draft_saved", "researcher_asked", "tool_blocked", "turn_blocked",
	"yuki_observed", "yuki_cancel", "log_repaired"}

// snapshot reads the job from an event, nil from a note. It reports false for
// an event that does not say what the job store would have written.
func snapshot(e jobs.Event) (*jobs.Job, bool) {
	var kind struct{ Schema string }
	declared := json.Unmarshal(e.Data, &kind) == nil && kind.Schema == jobSchema
	rows := states[e.Type]
	if !declared && rows == nil && (e.JobID == "" || slices.Contains(notes, e.Type)) {
		return nil, true
	}
	var j jobs.Job
	ok := declared && json.Unmarshal(e.Data, &j) == nil && j.ID != "" && j.ID == e.JobID &&
		j.TaskID != "" && j.TaskID == e.TaskID && slices.Contains(rows[j.Exec], j.Waiting)
	return &j, ok
}

// Of all job events only these two groups are news for the researcher.
var (
	results   = []string{"exited", "reused", "blocked"}
	questions = []string{"registered", "waiting", "unverified"}
)

func progress(study Study, entry lineage.StudyEntry, r Reader) (Progress, bool) {
	p := Progress{Study: study, Label: entry.Question}
	visit, err := r.Snapshot(study)
	if err != nil {
		return p, false
	}
	events, err := r.Work(study)
	if err != nil {
		return p, false
	}
	if pos := visit.Target.Pos; pos != nil {
		p.Place = &pos.Place
		if !slices.ContainsFunc(entry.Branches, func(b lineage.BranchEntry) bool {
			return b.ID == p.Place.Branch && slices.ContainsFunc(b.Runs, func(run lineage.RunEntry) bool { return run.RunID == p.Place.Run })
		}) {
			return p, false
		}
	}
	// A leave row holds the last job event that the researcher had seen.
	var left int64
	for _, e := range visit.Events {
		if e.Type == "leave" {
			left = *e.EventsSeq
		}
	}
	// Each job counts by its last state. A question that was settled since, or
	// a result that a later state replaced, is no longer news.
	type state struct {
		jobs.Job
		asked, ended int64 // The last event of each group.
	}
	current := map[string]state{}
	for _, e := range events {
		j, ok := snapshot(e)
		if !ok {
			return p, false
		}
		if j == nil {
			continue
		}
		now := current[j.ID]
		now.Job = *j
		if slices.Contains(questions, e.Type) {
			now.asked = e.Seq
		}
		if slices.Contains(results, e.Type) {
			now.ended = e.Seq
		}
		current[j.ID] = now
	}
	for _, j := range current {
		news := j.Terminal() && j.ended > left
		if undecided(j.Job) {
			p.PendingDecisions++
			news = j.asked > left
		} else if j.Waiting == "" && (j.Exec == "intent" || j.Exec == "started") {
			p.Running++
		}
		if news {
			p.Unread++
		}
	}
	return p, true
}

// undecided work needs the researcher. A running process that the researcher
// paused does not.
func undecided(j jobs.Job) bool {
	return j.Exec == "unverified" || !j.Terminal() && j.Waiting != "" && !(j.Waiting == "paused" && j.Exec == "started")
}
