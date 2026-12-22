package decision

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Preview says what a decision would change and what it rests on. Its digest
// covers all of it, so nothing here may depend on the request or on the time.
type Preview struct {
	Schema   string   `json:"schema"`
	SHA256   string   `json:"preview_sha256"`
	Content  Content  `json:"content"`
	Versions Versions `json:"versions"`
	Groups   []Group  `json:"groups"`
	// An adoption that conflicts with others is recorded as undetermined.
	Status    string        `json:"status,omitempty"`
	Conflicts []string      `json:"conflicts"`
	Passage   *Passage      `json:"passage,omitempty"`
	Notes     []NoteVersion `json:"notes"`
	Work      []Work        `json:"work"`
	Later     []Later       `json:"later"`
}

// Content is the decision itself, with every reference completed.
type Content struct {
	Kind      string             `json:"kind"`
	Study     record.Study       `json:"study"`
	By        string             `json:"by"`
	Reason    string             `json:"reason"`
	Evidence  []record.Ref       `json:"evidence"`
	Exception *record.Exception  `json:"exception,omitempty"`
	Text      *record.Text       `json:"text,omitempty"`
	Mainline  *record.Choice     `json:"mainline,omitempty"`
	Hold      *record.Hold       `json:"hold,omitempty"`
	Withdraw  *record.Withdrawal `json:"withdraw,omitempty"`
}

// Versions are the inputs that can change while the researcher reads.
type Versions struct {
	Inputs   []record.Ref `json:"inputs"`
	Mainline int          `json:"mainline"`
	Run      string       `json:"mainline_run"`
	// Notes are the versions that the mainline has now. They and Next are only
	// set if the decision is about the mainline.
	Notes     map[string]int `json:"mainline_notes,omitempty"`
	Next      *Line          `json:"next_mainline,omitempty"`
	Previews  []record.Ref   `json:"previews"`  // of proposals, as far as they were read
	Decisions []string       `json:"decisions"` // those in force
}

// Line is what a mainline is made of.
type Line struct {
	Branch    string         `json:"branch"`
	Run       string         `json:"run"`
	RunSHA256 string         `json:"run_sha256"`
	Notes     map[string]int `json:"notes"`
}

// Cause is one reason for a change: a change of a lever, an exception, a change
// of code or a passage of text.
type Cause struct {
	Kind     string `json:"kind"`
	Proposal string `json:"proposal,omitempty"`
	Lever    string `json:"lever,omitempty"`
	Key      string `json:"key,omitempty"`
	Old      string `json:"old,omitempty"`
	New      string `json:"new,omitempty"`
	// Leaves marks what no longer applies after the decision.
	Leaves bool `json:"leaves,omitempty"`
}
type Affected struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Detail string `json:"detail"`
}

// Group lists what one cause touches: the estimates that have to run again, what
// else it can be traced to although nobody computed it, and what was computed.
// None of it is authorized by the decision.
type Group struct {
	Cause     Cause `json:"cause"`
	Previewed bool  `json:"previewed"`
	// Untraceable says that no declared flow leads from the cause to an estimate,
	// so that empty lists do not mean that nothing depends on it.
	Untraceable bool       `json:"untraceable,omitempty"`
	Required    []Affected `json:"required"`
	Candidates  []Affected `json:"candidates"`
	Computed    []Affected `json:"computed"`
}

// Passage shows the text of the target that changes.
type Passage struct {
	Start        int      `json:"start"`
	Before       string   `json:"before"`
	After        string   `json:"after"`
	SourceLatest int      `json:"source_latest"` // newer than the version that is taken, if they differ
	Overlaps     []string `json:"overlaps"`      // decisions whose text would be cut
	// Review names decisions whose text was edited since, or whose place cannot
	// be told any more. Whether this change cuts them is for the researcher.
	Review []string `json:"review"`
}

// NoteVersion is a note whose version differs between two mainlines.
type NoteVersion struct {
	Node string `json:"node"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// Work is a job in the scope of a decision. Before is its state at the time of
// the deferral that is withdrawn.
type Work struct {
	Job    string `json:"job_id"`
	Kind   string `json:"kind"`
	Task   string `json:"task_id"`
	State  string `json:"state"`
	Before string `json:"before,omitempty"`
	// Effect is stop, block, verify or continue, and after a withdrawal also
	// resume or ended.
	Effect string `json:"effect"`
}

// Later is a decision that still holds beside the one that is withdrawn.
type Later struct {
	Decision string       `json:"decision"`
	Kind     string       `json:"kind"`
	At       string       `json:"at"`
	Reason   string       `json:"reason"`
	Outputs  []record.Ref `json:"outputs"`
	Fate     string       `json:"fate"` // kept or replaced
}

func newPreview() *Preview {
	return &Preview{Schema: "ariadne.decision-preview/v1", Conflicts: []string{}, Groups: []Group{}, Notes: []NoteVersion{}, Work: []Work{}, Later: []Later{}}
}

// seal completes the preview and its digest.
func (t *draft) seal() {
	x, p := t.x, t.p
	p.Content = Content{x.Kind, x.Study, x.DecidedBy, x.Reason, x.Evidence, x.Exception, x.Text, x.Mainline, x.Hold, x.Withdraw}
	p.Versions = Versions{Inputs: append([]record.Ref{}, x.Inputs...), Mainline: t.current.Version, Run: t.current.Run, Previews: append([]record.Ref{}, t.read...), Decisions: []string{}}
	if n := t.next; n != nil {
		p.Versions.Notes, p.Versions.Next = t.current.Notes, &Line{n.Branch, n.Run, n.RunSHA256, n.Notes}
	}
	for _, d := range t.log.Effective() {
		p.Versions.Decisions = append(p.Versions.Decisions, d.ID)
	}
	p.SHA256 = ""
	p.SHA256 = fs.Digest(p)
}

// Which preview of a proposal counts, if not a version of it.
const latest, none = 0, -1

// onRecord loads a run that an earlier decision or a proposal names. It returns
// nothing if the run is gone from the archive.
func (t *draft) onRecord(run string) (*branch.Facts, error) {
	if _, e := t.Pin(record.Ref{Kind: "run", ID: run}); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	return t.Facts(run)
}

// computed reads a preview of a proposal and notes that the decision used it.
func (t *draft) computed(id string, version int) (*branch.Preview, error) {
	if version == latest {
		versions, e := t.PreviewVersions(id)
		if e != nil {
			return nil, e
		}
		if len(versions) == 0 {
			return nil, nil
		}
		version = slices.Max(versions)
	}
	if version == none {
		return nil, nil
	}
	v, e := t.ReadPreview(id, version)
	if e != nil {
		return nil, e
	}
	ref, e := t.Pin(record.Ref{Kind: "preview", ID: id, Version: version})
	t.read = merge(t.read, ref)
	return v, e
}

// causes groups the computed preview of a proposal by what causes each change.
// Without one it still tells what depends on the change.
func (t *draft) causes(id string, version int, leaves bool) error {
	p, e := t.Proposal(id)
	if errors.Is(e, os.ErrNotExist) {
		// The run came from another workspace, without its proposal.
		t.p.Groups = append(t.p.Groups, Group{Cause: Cause{Kind: "change", Proposal: id, Leaves: leaves}, Untraceable: true, Required: []Affected{}, Candidates: []Affected{}, Computed: []Affected{}})
		return nil
	}
	if e != nil {
		return e
	}
	v, e := t.computed(id, version)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	detail := "未重算"
	previewed := v != nil
	if !previewed {
		v, detail = &branch.Preview{}, "未计算"
	}
	f, e := t.onRecord(p.Base.Run)
	if e != nil {
		return e
	}
	var reached []branch.Reached
	if f != nil {
		reached = f.Reaches()
	}
	unit := func(kind, key string) string {
		if kind == "record" {
			return f.Member(key, "unit")
		}
		return key
	}
	add := func(c Cause, touches func(kind, key string) bool) {
		c.Proposal, c.Leaves = id, leaves
		g := Group{Cause: c, Previewed: previewed, Untraceable: len(reached) == 0, Required: []Affected{}, Candidates: []Affected{}, Computed: []Affected{}}
		if f == nil {
			t.p.Groups = append(t.p.Groups, g)
			return
		}
		for _, x := range reached {
			if a := (Affected{x.Kind, x.ID, detail}); x.Kind == "estimate" {
				g.Required = append(g.Required, a)
			} else {
				g.Candidates = append(g.Candidates, a)
			}
		}
		for _, x := range v.NearMisses {
			if near(f, p.Scope, c, x.Key) {
				g.Candidates = append(g.Candidates, Affected{map[bool]string{true: "unit", false: "record"}[p.Scope == "group"], x.Key, x.Reason})
			}
		}
		computed := func(kind, key, detail string) {
			if touches(kind, key) {
				g.Computed = append(g.Computed, Affected{kind, key, detail})
			}
		}
		for _, x := range v.Records {
			computed("record", x.Key, x.Change)
		}
		for _, x := range v.Units {
			computed("unit", x.Unit, x.Old["numerator"]+"/"+x.Old["denominator"]+" → "+x.New["numerator"]+"/"+x.New["denominator"])
		}
		for _, x := range v.Sample.Added {
			computed("sample", x, "added")
		}
		for _, x := range v.Sample.Removed {
			computed("sample", x, "removed")
		}
		t.p.Groups = append(t.p.Groups, g)
	}
	all := func(string, string) bool { return true }
	if p.Code != nil {
		add(Cause{Kind: "code", Key: p.Code.ID}, all)
	}
	for _, c := range p.Changes {
		keys := slices.Concat(c.Add, c.Remove)
		if len(keys) == 0 {
			add(Cause{Kind: "change", Lever: c.Lever, Old: c.Old, New: c.New}, all)
		}
		for _, key := range keys {
			cause := Cause{Kind: "exception", Lever: c.Lever, Key: key, New: "add"}
			if slices.Contains(c.Remove, key) {
				cause.New = "remove"
			}
			add(cause, func(kind, k string) bool {
				switch c.Lever {
				case "restore_record":
					// Exceptions in one unit share what follows from them.
					return k == key || unit(kind, k) == f.Member(key, "unit") && !(kind == "record" && slices.Contains(keys, k))
				case "exclude_product":
					return f.Product(unit(kind, k)) == key
				}
				return unit(kind, k) == key
			})
		}
	}
	return nil
}

// near reports whether an object that was left out belongs to one cause.
func near(f *branch.Facts, scope string, c Cause, key string) bool {
	if scope == "record" && c.Lever == "restore_record" {
		return f.Member(key, "group") == f.Member(c.Key, "group")
	}
	return true
}

// wording groups a change of one note. The notes on other branches keep theirs.
func (t *draft) wording(target notes.Key, op, before, after string) error {
	g := Group{Cause: Cause{Kind: "text", Key: target.Node, Old: before, New: after, Leaves: op == "withdraw"}, Previewed: true, Required: []Affected{}, Candidates: []Affected{},
		Computed: []Affected{{"note", target.Branch + "/" + target.Node, op}}}
	branches, e := fs.Names(t.Workspace(), "notes/"+target.Study)
	if e != nil {
		return e
	}
	slices.Sort(branches)
	for _, b := range branches {
		if strings.HasPrefix(b, ".") || b == target.Branch {
			continue
		}
		vs, e := notes.HistoryLocked(t.Workspace(), notes.Key{Study: target.Study, Branch: b, Node: target.Node})
		if e != nil {
			return e
		}
		if len(vs) > 0 {
			g.Candidates = append(g.Candidates, Affected{"note", b + "/" + target.Node, "其他分支的同一节点笔记，保持原文"})
		}
	}
	t.p.Groups = append(t.p.Groups, g)
	return nil
}

// turn compares two mainlines: the changes that only one of the runs has, the
// notes, and the work on the new branch.
func (t *draft) turn(next Mainline) error {
	t.next = &next
	come, e := t.ancestry(next.Run)
	if e != nil {
		return e
	}
	var leave []ancestor
	if t.current.Run != "" {
		if leave, e = t.ancestry(t.current.Run); e != nil {
			return e
		}
	}
	for i, runs := range [][]ancestor{come, leave} {
		other := [][]ancestor{leave, come}[i]
		for _, a := range runs {
			if a.proposal == "" || slices.Contains(other, a) {
				continue
			}
			if e = t.causes(a.proposal, a.preview, i == 1); e != nil {
				return e
			}
		}
	}
	nodes := []string{}
	for _, m := range []map[string]int{t.current.Notes, next.Notes} {
		for node := range m {
			nodes = append(nodes, node)
		}
	}
	slices.Sort(nodes)
	for _, node := range slices.Compact(nodes) {
		from, to := t.current.Notes[node], next.Notes[node]
		if t.current.Branch != next.Branch || from != to {
			t.p.Notes = append(t.p.Notes, NoteVersion{node, from, to})
		}
	}
	return t.work(record.Impact{Scope: "branch", ID: next.Branch}, "")
}

type ancestor struct {
	run, proposal string
	preview       int
}

// ancestry follows a run to the one that nobody derived, or as far as the archive
// goes.
func (t *draft) ancestry(run string) ([]ancestor, error) {
	var out []ancestor
	for {
		f, e := t.onRecord(run)
		if e != nil {
			return nil, e
		}
		if f == nil {
			return out, nil
		}
		if f.Origin == nil {
			return append(out, ancestor{run: run}), nil
		}
		out = append(out, ancestor{run, f.Origin.Proposal, f.Origin.Preview.Version})
		run = f.Origin.BaseRun
	}
}
