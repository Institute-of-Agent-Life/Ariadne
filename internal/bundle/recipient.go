package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/notes"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/session"
)

// Whoever opens a handoff has to find the same in force as the sender does. So
// what cannot be told without something that is withheld goes with it, and the
// rest is read once the way that the recipient will.

// made is one decision of the study, from whichever copies of it are there.
type made struct {
	copies  []string        // its record, its intent and the index of its request
	outputs []decisions.Ref // files that it wrote
	pins    []decisions.Ref // those of other decisions and the notes that it names
	ends    string          // the decision that it withdraws
	index   string          // which its intent names
}

func intentPath(request string) string { return "workspace/decisions/intents/" + request + ".json" }

func recordPath(id string) string { return "workspace/" + decisions.Path(id) }

// made reads the decisions of the study.
func (c *catalog) made() map[string]*made {
	out := map[string]*made{}
	for _, p := range slices.Sorted(maps.Keys(c.files)) {
		var in decisions.Intent
		var e error
		switch f := c.files[p]; f.via {
		case "decision":
			e = json.Unmarshal(f.data, &in.Decision)
		case "intent":
			e = json.Unmarshal(f.data, &in)
		default:
			continue
		}
		x := in.Decision
		if e != nil || x.Study != decisions.Study(c.study) {
			continue // damage shows when the decisions are read
		}
		m := out[x.ID]
		if m == nil {
			m = &made{}
			out[x.ID] = m
			for _, kind := range []string{"decision", "adoption"} {
				if index := "workspace/" + decisions.IndexFile(kind, x.RequestID); c.files[index].via != "" {
					m.copies = append(m.copies, index)
				}
			}
		}
		m.copies = append(m.copies, p)
		if in.Index != nil {
			m.index = "workspace/" + in.Index.Path
		}
		named := slices.Concat(x.Inputs, x.Evidence, x.Outputs)
		if w := x.Withdraw; w != nil {
			m.ends = w.TargetDecision
			if w.FromPoint != nil && w.FromPoint.File != "" {
				named = append(named, *w.FromPoint)
			}
			for _, item := range slices.Concat(w.Carried, w.NotCarried) {
				named = append(named, item.Ref)
			}
		}
		for i, r := range named {
			if !slices.Contains([]string{"note", "mainline", "adoption", "decision"}, r.Kind) {
				continue
			}
			if n := i - len(x.Inputs) - len(x.Evidence); n >= 0 && n < len(x.Outputs) {
				m.outputs = append(m.outputs, r)
			} else {
				m.pins = append(m.pins, r)
			}
		}
	}
	return out
}

// member is the file of a reference in this catalog.
func member(r decisions.Ref) string {
	name, _ := r.Path()
	return "workspace/" + name
}

// chained finds the directory of a history: what it holds is read together.
var chained = regexp.MustCompile("^workspace/(?:notes/[^/]+/[^/]+/[^/]+|sessions/[^/]+/breakpoints/[^/]+)/")

func chains(files map[string]source) map[string][]string {
	out := map[string][]string{}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if dir := chained.FindString(p); dir != "" && files[p].via == "folder" {
			out[dir] = append(out[dir], p)
		}
	}
	return out
}

// ties lists for each file those that cannot be told without it. A version of the
// mainline is not among them, because nothing may be missing there.
func (c *catalog) ties() map[string][]string {
	out := map[string][]string{}
	need := func(p string, by ...string) { out[p] = append(out[p], by...) }
	together := func(files ...string) {
		for i, p := range files {
			need(p, files[(i+1)%len(files)])
		}
	}
	made := c.made()
	for _, m := range made {
		files := slices.Clone(m.copies)
		for _, r := range m.outputs {
			if r.Kind != "mainline" {
				files = append(files, member(r))
			}
		}
		together(files...)
		// Without its end a decision would be in force again.
		if old := made[m.ends]; old != nil {
			together(files[0], old.copies[0])
		}
		for _, r := range slices.Concat(m.pins, m.outputs) {
			need(member(r), files[0])
		}
	}
	for dir, files := range chains(c.files) {
		together(files...)
		study, id, found := strings.Cut(strings.TrimSuffix(dir, "/"), "/breakpoints/")
		if !found {
			continue
		}
		log := study + "/activity.jsonl"
		for line := range bytes.SplitSeq(c.files[log].data, []byte("\n")) {
			var ev session.Event
			if json.Unmarshal(line, &ev) == nil && (ev.Breakpoint == id || ev.Pos != nil && ev.Pos.Breakpoint != nil && *ev.Pos.Breakpoint == id) {
				need(files[0], log)
				break
			}
		}
		for _, p := range files {
			var v session.Version
			if json.Unmarshal(c.files[p].data, &v) == nil && v.EventSHA256 != "" {
				need(log, p)
			}
		}
	}
	return out
}

// complete withholds what depends on something withheld, for the same reason.
func (c *catalog) complete(withheld map[string]Reason, profile Profile) {
	ties := c.ties()
	todo := slices.Sorted(maps.Keys(withheld))
	for len(todo) > 0 {
		p := todo[0]
		todo = todo[1:]
		for _, next := range ties[p] {
			f, there := c.files[next]
			if !there || withheld[next] != "" {
				continue
			}
			withheld[next] = withheld[p]
			todo = append(todo, next)
			if profile == Share {
				f.class = Unknown
				c.files[next] = f
			}
		}
	}
}

// followed refuses a handoff that lacks a part of the mainline: a version, its
// decision or a note that it pins. The versions build on each other and the last
// one applies, so the recipient would find the history damaged or take an earlier
// choice for the present one. The error names everything that is missing or that
// is kept back.
func (c *catalog) followed(withheld map[string]Reason) error {
	dir := path.Dir(decisions.MainlineFile(decisions.Study(c.study), 1)) + "/"
	need := map[string]bool{} // and whether to name it also if it is kept back
	decided := func(id, request string) {
		need[recordPath(id)] = true
		need[intentPath(request)] = need[intentPath(request)]
	}
	last := 0
	version := func(name string) {
		n := 0
		fmt.Sscanf(strings.TrimPrefix(name, dir), "v%d.json", &n)
		last = max(last, n)
	}
	for p, f := range c.files {
		name := strings.TrimPrefix(p, "workspace/")
		if strings.HasPrefix(name, dir) {
			version(name)
			var m decision.Mainline
			if json.Unmarshal(f.data, &m) != nil || !storage.ID(m.DecisionRequestID) {
				continue // damage shows when the history is read
			}
			decided(decisions.ID(m.DecisionRequestID), m.DecisionRequestID)
			pinned(need, m)
		}
		// The index alone still tells what a request had written.
		var x struct {
			Request  string `json:"request_id"`
			Complete bool
			Planned  []string
		}
		if f.via == "http" && json.Unmarshal(f.data, &x) == nil && x.Complete && storage.ID(x.Request) {
			for _, name := range x.Planned {
				if strings.HasPrefix(name, dir) {
					version(name)
					decided(decisions.ID(x.Request), x.Request)
				}
			}
		}
	}
	for _, m := range c.made() {
		for _, r := range m.outputs {
			if r.Kind == "mainline" {
				version(r.File)
				if m.index != "" {
					need[m.index] = false
				}
			}
		}
	}
	for n := range min(last, len(c.files)+1) { // among so many one is missing if the last is later
		need[fmt.Sprintf("workspace/%sv%d.json", dir, n+1)] = true
	}
	return c.lacking(need, withheld)
}

// pinned adds the notes that a version of the mainline names to what is needed.
func pinned(need map[string]bool, m decision.Mainline) {
	for node, n := range m.Notes {
		need["workspace/"+decisions.NoteFile(m.Study, m.Branch, node, n)] = true
	}
}

// lacking names the needed files that are missing, and those that are kept back if
// the map says so.
func (c *catalog) lacking(need map[string]bool, withheld map[string]Reason) error {
	var missing []string
	for p, named := range need {
		if _, there := c.files[p]; !there || named && withheld[p] != "" {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fail(Interrupted, missing...)
	}
	return nil
}

// undecided refuses to export a log of decisions that has a gap.
func undecided() error { return fail(Unclassified, "workspace/decisions") }

// readable reads what goes along the way that whoever opens the bundle will, and
// compares it with what the sender has. Damage to what stays behind, or to
// another study, does not matter here. A share says only when something was
// decided, and neither what the mainline is nor what the notes are.
func (c *catalog) readable(withheld map[string]Reason, profile Profile) error {
	dir, e := os.MkdirTemp("", "ariadne-recipient-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	for _, name := range []string{"/runs", "/workspace"} {
		if e = os.Mkdir(dir+name, 0700); e != nil {
			return e
		}
	}
	d, e := branch.Open(dir+"/runs", dir+"/workspace")
	if e != nil {
		return e
	}
	defer d.Close()
	kept := maps.Clone(c.files)
	maps.DeleteFunc(kept, func(p string, _ source) bool { return withheld[p] != "" })
	if e = lay(d.Workspace(), kept, profile); e != nil {
		return e
	}
	log, e := c.decided(d.Workspace(), profile)
	if e != nil || profile == Share {
		return e
	}
	if _, e = d.AdoptionHistory(); e != nil {
		return fail(Unclassified, "workspace/adoptions")
	}
	study := refs.Study(c.study)
	if _, e = decision.Chosen(d.Workspace(), log, study); e != nil {
		return fail(Unclassified, "workspace/mainline/"+study.Dir())
	}
	var drafts []string
	for dir, files := range chains(kept) {
		at := strings.Split(dir, "/")
		if at[1] == "sessions" {
			drafts = append(drafts, absent(dir, files)...)
		} else if _, e = notes.HistoryLocked(d.Workspace(), notes.Key{Study: study, Branch: at[3], Node: at[4]}); e != nil {
			if lost := absent(dir, files); lost != nil {
				files = lost
			}
			return fail(Unclassified, files...)
		}
	}
	if _, _, e = (&session.Store{Workspace: dir + "/workspace", Study: study}).Committed(true); e == nil {
		return nil
	}
	if drafts == nil {
		drafts = slices.Collect(maps.Keys(kept))
		drafts = slices.DeleteFunc(drafts, func(p string) bool { return kept[p].class != Session })
	}
	return fail(Unclassified, slices.Sorted(slices.Values(drafts))...)
}

// lay writes the records that tell what is in force. A share leaves the mainline
// out, but its decisions have to be read with what they wrote.
func lay(r *os.Root, kept map[string]source, profile Profile) error {
	write := func(name string, data []byte) error {
		if e := storage.Parents(r, name, true); e != nil {
			return e
		}
		return r.WriteFile(name, data, 0600)
	}
	classes := []Class{DecisionFile, Adoption, Mainline, Note, Session}
	for p, f := range kept {
		if f.via != "http" && !slices.Contains(classes, f.class) {
			continue
		}
		if e := write(strings.TrimPrefix(p, "workspace/"), f.data); e != nil {
			return e
		}
		var in decisions.Intent
		if profile != Share || f.via != "intent" || json.Unmarshal(f.data, &in) != nil {
			continue
		}
		for _, x := range in.Files {
			if _, there := kept["workspace/"+x.Path]; there || !strings.HasPrefix(x.Path, "mainline/") || !storage.Path(x.Path) {
				continue
			}
			if e := write(x.Path, x.Data); e != nil {
				return e
			}
		}
	}
	return nil
}

// decided reads the decisions. Each has to be ended by the same one as here, and
// what it was made from has to be as it was.
func (c *catalog) decided(r *os.Root, profile Profile) (decisions.Log, error) {
	log, e := decisions.All(r)
	if e != nil {
		return nil, undecided()
	}
	made := c.made()
	ended := map[string]string{}
	for id, m := range made {
		if m.ends != "" {
			ended[m.ends] = id
		}
	}
	for _, x := range log {
		m := made[x.ID]
		if m == nil {
			return nil, undecided()
		}
		broken := log.WithdrawnBy(x.ID) != ended[x.ID]
		for _, r := range m.pins {
			f, there := c.files[member(r)]
			if there || r.Kind != "mainline" || profile != Share {
				broken = broken || estmodel.SHA(f.data) != r.SHA256
			}
		}
		if broken {
			return nil, fail(Unclassified, slices.Sorted(slices.Values(m.copies))...)
		}
	}
	return log, nil
}

// unchosen returns the mainline of a study for which none was chosen. It goes along
// only with the notes that it names, as every chosen version does. The run may stay
// behind.
func (c *catalog) unchosen(runs, work string, withheld map[string]Reason) (*decision.Mainline, error) {
	m, e := c.implicit(runs, work)
	if m == nil || e != nil {
		return nil, e
	}
	need := map[string]bool{}
	pinned(need, *m)
	return m, c.lacking(need, withheld)
}

// implicit is what applies before the first choice. An opened handoff passes on
// what its sender had.
func (c *catalog) implicit(runs, work string) (*decision.Mainline, error) {
	if _, chosen := c.files["workspace/"+decisions.MainlineFile(decisions.Study(c.study), 1)]; chosen || c.imported {
		return c.told, nil
	}
	d, e := branch.Open(runs, work)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	m, e := decision.Implicit(d, decisions.Study(c.study))
	return &m, e
}

// absent names the versions that a history lacks.
func absent(dir string, files []string) (out []string) {
	last := 0
	for _, p := range files {
		n := 0
		fmt.Sscanf(strings.TrimPrefix(p, dir), "v%d.json", &n)
		last = max(last, n)
	}
	for n := range min(last, len(files)+1) {
		if p := fmt.Sprintf("%sv%d.json", dir, n+1); !slices.Contains(files, p) {
			out = append(out, p)
		}
	}
	return out
}
