package record

import (
	"encoding/json"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var digest = regexp.MustCompile("^[0-9a-f]{64}$")

// entries says for each entry which request index its decisions complete, and
// whether they confirm a preview.
var entries = map[string]struct {
	index   string
	preview bool
}{
	EntryDecision: {"decision", true}, EntryCLI: {"decision", true}, EntryLegacy: {"adoption", false}, EntryMigrated: {},
}

// kinds says for each kind what a decision has to contain and to write. A new
// kind is a new row, and its content is counted in contents.
var kinds = map[string]func(*Decision) bool{
	AdoptException: func(d *Decision) bool {
		return d.Exception != nil && fs.ID(d.Exception.Proposal) && fs.ID(d.Exception.Run) && !blank(d.ExecutedBy) && d.writes("adoption", 1, 1)
	},
	AdoptText: func(d *Decision) bool {
		return d.Text != nil && d.Text.valid() && d.writes("note", 1, 1) &&
			d.Outputs[0].File == NoteFile(d.Study, d.Text.TargetNote.Branch, d.Text.TargetNote.Node, d.Text.TargetBaseVersion+1)
	},
	Mainline: func(d *Decision) bool {
		// The first choice also writes down what had been the mainline until then.
		if d.Mainline == nil || !fs.ID(d.Mainline.Run) || blank(d.Mainline.Scope) || !d.writes("mainline", 1, 2) || len(d.Outputs) == 2 && d.Mainline.BaseVersion != 0 {
			return false
		}
		for i, out := range d.Outputs {
			if out.File != MainlineFile(d.Study, d.Mainline.BaseVersion+1+i) {
				return false
			}
		}
		return true
	},
	Defer: func(d *Decision) bool {
		return d.Hold != nil && d.Hold.valid(d.Study) && !blank(d.Hold.ReopenCondition) && d.stops()
	},
	Reject: func(d *Decision) bool { return d.Hold != nil && d.Hold.valid(d.Study) && d.stops() },
	Withdraw: func(d *Decision) bool {
		w := d.Withdraw
		if w == nil || !fs.ID(w.TargetDecision) || w.TargetDecision == d.ID || w.Carried == nil || w.NotCarried == nil ||
			slices.ContainsFunc(slices.Concat(w.Carried, w.NotCarried), func(x Item) bool { return !x.pinned() }) {
			return false
		}
		if w.FromPoint == nil {
			return len(d.Outputs) == 0
		}
		if !slices.Contains([]string{"note", "mainline"}, w.FromPoint.Kind) || !d.writes(w.FromPoint.Kind, 1, 1) {
			return false
		}
		if *w.FromPoint == (Ref{Kind: "note"}) {
			return true // before the first version
		}
		return w.FromPoint.pinned() && path.Dir(w.FromPoint.File) == path.Dir(d.Outputs[0].File) && w.FromPoint.Version < d.Outputs[0].Version
	},
}

func (d *Decision) contents() (n int) {
	for _, set := range []bool{d.Exception != nil, d.Text != nil, d.Mainline != nil, d.Hold != nil, d.Withdraw != nil} {
		if set {
			n++
		}
	}
	return n
}

func (d *Decision) valid() bool {
	entry, known := entries[d.Entry]
	kind := kinds[d.Kind]
	_, e := time.Parse(time.RFC3339Nano, d.At)
	migrated := d.Entry == EntryMigrated
	if !known || kind == nil || e != nil || d.Schema != "ariadne.decision/v1" || !fs.ID(d.RequestID) || d.ID != ID(d.RequestID) || !fs.ID(d.Study.ID) ||
		blank(d.ProposedBy) || blank(d.DecidedBy) || d.Inputs == nil || d.Outputs == nil ||
		!entry.preview && d.Kind != AdoptException || entry.preview != (d.PreviewSHA256 != nil) || entry.preview && !digest.MatchString(*d.PreviewSHA256) {
		return false
	}
	// Nobody recorded what had been seen before decisions existed, and the
	// proposal with the reason and the evidence can be lost.
	if migrated != (d.Seen == nil) || !migrated && (blank(d.Reason) || d.Evidence == nil) {
		return false
	}
	if slices.ContainsFunc(slices.Concat(d.Inputs, d.Evidence, d.Outputs), func(r Ref) bool { return !r.pinned() }) {
		return false
	}
	return d.contents() == 1 && kind(d)
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

// pinned reports whether a reference tells exactly what it was made to.
func (r Ref) pinned() bool {
	_, e := r.Path()
	if r.Kind == "job" || r.Kind == "task" {
		return e == nil && r.SHA256 == "" && r.State != ""
	}
	return e == nil && digest.MatchString(r.SHA256) && r.State == ""
}

func (d *Decision) writes(kind string, least, most int) bool {
	return least <= len(d.Outputs) && len(d.Outputs) <= most && !slices.ContainsFunc(d.Outputs, func(r Ref) bool { return r.Kind != kind })
}

// stops reports that a decision lists only the work that it found.
func (d *Decision) stops() bool { return d.writes("job", 0, len(d.Outputs)) }

func (t Text) valid() bool {
	return fs.ID(t.SourceNote.Branch) && fs.ID(t.SourceNote.Node) && fs.ID(t.TargetNote.Branch) && fs.ID(t.TargetNote.Node) &&
		t.SourceVersion > 0 && 0 <= t.SourceStart && t.SourceStart < t.SourceEnd && t.TargetBaseVersion >= 0 && 0 <= t.TargetStart && t.TargetStart <= t.TargetEnd &&
		(t.Op == "insert" && t.TargetStart == t.TargetEnd || t.Op == "replace" && t.TargetStart < t.TargetEnd)
}

func (h Hold) valid(s Study) bool {
	if t := h.Target; thoughts[t.Kind] != "" {
		claim, e := t.Claim()
		return e == nil && t.pinned() && t.File == Thought(s, t.Kind, t.ID, t.Version, "").File && h.ClaimSHA256 == claim && h.Impact == Impact{t.Kind, t.ID}
	}
	return h.Target.Kind == "proposal" && h.Target.pinned() && digest.MatchString(h.ClaimSHA256) &&
		slices.Contains([]string{"proposal", "branch", "task"}, h.Impact.Scope) && fs.ID(h.Impact.ID)
}

// ends reports whether a withdrawal fits the decision that it names.
func (d *Decision) ends(target *Decision) bool {
	if target == nil || target.Study != d.Study || target.Withdraw != nil {
		return false
	}
	back := target.Output("note")
	if back == nil {
		back = target.Output("mainline")
	}
	if back == nil || d.Withdraw.FromPoint == nil {
		return back == nil && d.Withdraw.FromPoint == nil
	}
	out := d.Outputs[0]
	return path.Dir(out.File) == path.Dir(back.File) && out.Version > back.Version
}

// valid is the one check of an intent, before it is written and before somebody
// else completes it.
func (in *Intent) valid(r *os.Root) bool {
	d := &in.Decision
	if in.Schema != "ariadne.decision-intent/v1" || in.RequestID != d.RequestID || in.Study != d.Study || !d.valid() {
		return false
	}
	if d.Withdraw != nil {
		if target, e := alone(r, d.Withdraw.TargetDecision); e != nil || !d.ends(target) {
			return false
		}
	}
	kind := entries[d.Entry].index
	if kind == "" {
		return in.Index == nil && len(in.Files) == 0 // its output was there before
	}
	// Work is listed among the outputs, but it is no file of the decision.
	files := slices.DeleteFunc(slices.Clone(d.Outputs), func(r Ref) bool { return r.Kind == "job" })
	if len(files) != len(in.Files) || in.Index == nil || in.Index.Path != IndexFile(kind, in.RequestID) {
		return false
	}
	planned := []string{}
	for i, f := range in.Files {
		if name, e := files[i].Path(); e != nil || f.Path != name || fs.Hash(f.Data) != files[i].SHA256 {
			return false
		}
		planned = append(planned, f.Path)
	}
	// Either way the index has a digest of the whole decision.
	id, result, decision := d.ID, fs.Hash(encode(d)), ""
	if kind == "adoption" {
		out := d.Output("adoption")
		id, result, decision, planned = out.ID, out.SHA256, result, []string{d.ID}
	}
	var x index
	return json.Unmarshal(in.Index.Data, &x) == nil && x.RequestID == in.RequestID && x.ID == id && x.Complete && x.Result == result && x.Decision == decision && slices.Equal(x.Planned, planned)
}

// index is what the file of a request says about the decision that it led to.
type index struct {
	RequestID string   `json:"request_id"`
	ID        string   `json:"id"`
	Complete  bool     `json:"complete"`
	Planned   []string `json:"planned"`
	Result    string   `json:"result_sha256"`
	Decision  string   `json:"decision_sha256"`
}

// IndexFile is where an entry keeps what it promised for a request.
func IndexFile(entry, request string) string {
	return "http-requests/" + entry + "/" + request + ".json"
}
