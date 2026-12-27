package policy

import (
	"encoding/json"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Covers reports whether the object of a grant without a run allows another
// one, and refuses either if it is malformed. Its owner is the package that
// defines these objects. Until that is set, no such grant is valid.
var Covers func(action string, granted, needed json.RawMessage) bool

// These actions may be granted for a study that has no run yet.
var runless = []string{"model_call", "propose", "read_source", "search_library"}

// The last two exist in no other form.
var onlyRunless = runless[2:]

// bound reports whether an object names anything of a run.
func (o Object) bound() bool {
	return o.SelectionSHA256 != "" || o.Excerpt || o.BaseRunSHA256 != "" || o.Selection != "" || o.SelectionVersion != 0 ||
		len(o.Scopes) > 0 || len(o.Scripts) > 0 || o.ChangeSHA256 != ""
}

// coversRunless never lets a grant of one form stand in for the other.
func (o Object) coversRunless(action string, needed Object) bool {
	return slices.Contains(runless, action) && Covers != nil && !needed.bound() && o.Study == needed.Study && o.Synthetic == needed.Synthetic &&
		len(o.Runless) > 0 && len(needed.Runless) > 0 && Covers(action, o.Runless, needed.Runless)
}

// sound checks the form of a grant before it is published.
func (g Grant) sound() bool {
	if len(g.Object.Runless) == 0 {
		return !slices.Contains(onlyRunless, g.Action)
	}
	var x struct {
		Study struct {
			ID        string         `json:"id"`
			Synthetic jobs.StudyKind `json:"synthetic"`
		} `json:"study"`
	}
	return json.Unmarshal(g.Object.Runless, &x) == nil && x.Study.ID == g.Object.Study &&
		x.Study.Synthetic == g.Object.Synthetic && g.Object.coversRunless(g.Action, g.Object)
}

// searchSeconds bounds one search and is what its reservation holds.
const searchSeconds = 60

// searched is what the grant of a literature search has to allow.
func searched(j *jobs.Job) (Object, error) {
	x, e := j.Search()
	if e != nil {
		return Object{}, e
	}
	return searchObject(x)
}

func searchObject(x jobs.SearchBinding) (Object, error) {
	raw, e := json.Marshal(map[string]any{"study": x.Study, "run": nil,
		"libraries": []any{map[string]any{"id": x.Library, "disciplines": x.Disciplines}}})
	return Object{Study: x.Study.ID, Synthetic: x.Study.Synthetic, WallSeconds: searchSeconds, Runless: raw}, e
}

// MaySearch says whether the researcher may ask a database now. It goes by the
// check that a search meets when it leaves, but for the limits.
func (p Policy) MaySearch(x jobs.SearchBinding) bool {
	o, e := searchObject(x)
	if e == nil {
		b := jobs.Binding{Kind: jobs.LibrarySearch, Executor: Local(), PolicyVersion: p.Version, GrantIDs: p.Given(Local(), "search_library")}
		_, e = p.Authorize(&jobs.Job{Binding: b}, o, "search_library")
	}
	return e == nil
}
