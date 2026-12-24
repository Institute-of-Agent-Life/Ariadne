package decision

import (
	"cmp"
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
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
	Notes map[string]int `json:"mainline_notes,omitempty"`
	Next  *Line          `json:"next_mainline,omitempty"`
	// Latest are the newest notes of the two branches, by branch and node. A
	// mainline pins those of its time, and the researcher may have gone on.
	Latest   map[string]map[string]int `json:"latest_notes,omitempty"`
	Previews []record.Ref              `json:"previews"` // of proposals, as far as they were read
	// Working is the unfinished work of the tasks given as evidence.
	Working   []record.Ref `json:"evidence_work,omitempty"`
	Decisions []string     `json:"decisions"` // those in force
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
	// HeldBy are the decisions already made, or still in force after a withdrawal,
	// that hold the work.
	HeldBy []string `json:"held_by,omitempty"`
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
		p.Versions.Latest = t.latest
	}
	p.Versions.Working = slices.SortedFunc(slices.Values(t.working), func(a, b record.Ref) int { return strings.Compare(a.ID, b.ID) })
	for _, d := range t.log.Effective() {
		p.Versions.Decisions = append(p.Versions.Decisions, d.ID)
	}
	p.SHA256 = ""
	p.SHA256 = fs.Digest(p)
}

// onRecord loads a run that an earlier decision or a proposal names. It returns
// nothing if the archive does not have that very run.
func (t *draft) onRecord(ref record.Ref) (*branch.Facts, error) {
	if _, e := t.Pin(ref); errors.Is(e, os.ErrNotExist) || errors.Is(e, branch.ErrStale) {
		return nil, nil
	}
	return t.Facts(ref.ID)
}

// known returns the proposal that a decision names, or nothing if this workspace
// does not have that very one.
func (t *draft) known(ref record.Ref) (*branch.Proposal, error) {
	if _, e := t.Pin(ref); ref.ID == "" || errors.Is(e, os.ErrNotExist) || errors.Is(e, branch.ErrStale) {
		return nil, nil
	}
	return t.Proposal(ref.ID)
}

// made groups the changes that a run was made with.
func (t *draft) made(x *baseline.Derivation, leaves bool) error {
	p, v, e := t.Source(x)
	if e != nil {
		return e
	}
	return t.causes(x.Proposal, p, v, leaves)
}

// proposed groups the changes of a proposal by its newest preview.
func (t *draft) proposed(ref record.Ref, leaves bool) error {
	p, e := t.known(ref)
	if e != nil || p == nil {
		return errors.Join(e, t.causes(ref.ID, nil, nil, leaves))
	}
	versions, e := t.PreviewVersions(p.ID)
	if e != nil {
		return e
	}
	var v *branch.Preview
	if len(versions) > 0 {
		if v, e = t.PreviewOf(p, slices.Max(versions), ""); e != nil {
			return e
		}
	}
	return t.causes(p.ID, p, v, leaves)
}

// causes groups the computed preview of a proposal by what causes each change.
// Without a preview it still tells what depends on the change, and without the
// proposal only that there was one.
func (t *draft) causes(id string, p *branch.Proposal, v *branch.Preview, leaves bool) error {
	if p == nil {
		t.p.Groups = append(t.p.Groups, Group{Cause: Cause{Kind: "change", Proposal: id, Leaves: leaves}, Untraceable: true, Required: []Affected{}, Candidates: []Affected{}, Computed: []Affected{}})
		return nil
	}
	detail := "未重算"
	previewed, seen := v != nil, v
	if !previewed {
		v, detail = &branch.Preview{}, "未计算"
	} else if ref, e := t.Pin(record.Ref{Kind: "preview", ID: id, Version: v.Version}); e != nil {
		return e
	} else {
		t.read = merge(t.read, ref) // the decision rests on it
	}
	f, e := t.onRecord(record.Ref{Kind: "run", ID: p.Base.Run, SHA256: p.Base.RunSHA256})
	if e != nil {
		return e
	}
	var reached []branch.Reached
	linked := false
	if f != nil {
		reached, linked = f.Reaches(p, seen)
	}
	unit := func(kind, key string) string {
		if kind == "record" {
			return f.Member(key, "unit")
		}
		return key
	}
	add := func(c Cause, touches func(kind, key string) bool) {
		c.Proposal, c.Leaves = id, leaves
		g := Group{Cause: c, Previewed: previewed, Untraceable: !linked, Required: []Affected{}, Candidates: []Affected{}, Computed: []Affected{}}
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
		if len(p.Replace) > 0 {
			for _, x := range v.DataChanges {
				if kind := tables[x.Level]; kind != "" {
					computed(kind, x.Key, differs(x))
				}
			}
			t.p.Groups = append(t.p.Groups, g)
			return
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

// tables names the rows of the three tables that a run with other inputs compares.
var tables = map[string]string{"membership": "record", "unit": "unit", "sample": "sample"}

// differs tells how one row differs. Any column can, not only those that count.
func differs(x branch.DataChange) string {
	value := func(s *string) string {
		if s == nil {
			return "—"
		}
		return *s
	}
	var out []string
	for _, f := range x.Fields {
		out = append(out, f.Column+" "+value(f.Old)+" → "+value(f.New))
	}
	list := strings.Join(out, "；")
	if x.Change == "changed" || list == "" {
		return cmp.Or(list, x.Change)
	}
	return x.Change + "：" + list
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
	branches, e := fs.Names(t.Workspace(), "notes/"+target.Study.Dir())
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
// notes, and the work on the two branches.
func (t *draft) turn(next Mainline) error {
	t.next, t.latest = &next, map[string]map[string]int{}
	come, e := t.ancestry(next)
	if e != nil {
		return e
	}
	var leave []ancestor
	if t.current.Run != "" {
		if leave, e = t.ancestry(t.current); e != nil {
			return e
		}
		if t.latest[t.current.Branch], e = notes.LatestLocked(t.Workspace(), refs.Study(t.r.Study), t.current.Branch); e != nil {
			return e
		}
	}
	if t.latest[next.Branch], e = notes.LatestLocked(t.Workspace(), refs.Study(t.r.Study), next.Branch); e != nil {
		return e
	}
	for i, runs := range [][]ancestor{come, leave} {
		other := [][]ancestor{leave, come}[i]
		for _, a := range runs {
			if a.origin == nil || slices.ContainsFunc(other, func(b ancestor) bool { return a.run == b.run }) {
				continue
			}
			if e = t.made(a.origin, i == 1); e != nil {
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
	if t.current.Branch != "" {
		if e = t.work(record.Impact{Scope: "branch", ID: t.current.Branch}, ""); e != nil {
			return e
		}
	}
	return t.work(record.Impact{Scope: "branch", ID: next.Branch}, "")
}

type ancestor struct {
	run    string
	origin *baseline.Derivation
}

// ancestry follows a mainline to the run that nobody derived, or as far as the
// archive goes.
func (t *draft) ancestry(m Mainline) (out []ancestor, e error) {
	for ref := (record.Ref{Kind: "run", ID: m.Run, SHA256: m.RunSHA256}); ; {
		f, e := t.onRecord(ref)
		if e != nil || f == nil {
			return out, e
		}
		out = append(out, ancestor{ref.ID, f.Origin})
		if f.Origin == nil {
			return out, nil
		}
		ref.ID, ref.SHA256 = f.Origin.BaseRun, f.Origin.BaseRunSHA256
	}
}
