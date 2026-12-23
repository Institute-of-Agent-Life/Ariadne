package tree

import (
	"cmp"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Lane is what happened in one branch since the researcher last looked at it.
type Lane struct {
	Node      Key      `json:"node"`
	Label     string   `json:"label"`
	State     string   `json:"state"`
	Activity  string   `json:"activity"`
	News      []Moment `json:"news"`
	Important []Notice `json:"important"`
	Pending   []string `json:"pending"` // ids of items
}

// Global is the whole study at a glance. Reading it is no activity of the study.
// SnapshotID names what it showed. It is null where nothing can be written.
type Global struct {
	Basis
	SnapshotID *string `json:"snapshot_id"`
	Lanes      []Lane  `json:"lanes"`
	// Elsewhere has what belongs to no node.
	Elsewhere Lane `json:"elsewhere"`
}

// snapshot is what one global view showed. Looking at the same again gives the
// same snapshot.
type snapshot struct {
	Study refs.Study `json:"study"`
	Seen  Seen       `json:"seen"`
}

// Snapshots that nobody confirmed are of no use after this time.
const snapshotAge = 30 * 24 * time.Hour

const snapshotDir = stateDir + "/view-snapshots"

func (t *Tree) Global(study refs.Study) (Global, error) {
	v, e := t.Open(study)
	if e != nil {
		return Global{}, e
	}
	g := v.global()
	if errors.Is(jobs.Received(t.Root), jobs.ErrReceived) {
		return g, nil
	}
	id, e := t.keep(snapshot{study, v.shown()})
	g.SnapshotID = &id
	return g, e
}

// news is what counts as new and was not seen in its lane or in the whole tree.
// A run that is on record itself stands for the job that made it.
func (v *View) news() []Moment {
	recorded := map[Key]bool{}
	for _, m := range v.moments {
		if m.Log == "" {
			recorded[m.Object] = true
		}
	}
	out := []Moment{}
	for _, m := range v.moments {
		if m.Log != "" && (!events[m.Event] || recorded[m.Object]) {
			continue
		}
		if !v.wasSeen(m) {
			out = append(out, m)
		}
	}
	slices.SortStableFunc(out, func(a, b Moment) int {
		if before(a.At, b.At) {
			return -1
		} else if before(b.At, a.At) {
			return 1
		}
		return cmp.Or(strings.Compare(a.Log, b.Log), cmp.Compare(a.Seq, b.Seq), strings.Compare(a.Object.String(), b.Object.String()))
	})
	return out
}

func (v *View) wasSeen(m Moment) bool {
	in := []string{""}
	for _, k := range m.Nodes {
		in = append(in, v.nodes[k].lane.String())
	}
	return slices.ContainsFunc(in, func(lane string) bool { return v.state.seen[lane].has(m) })
}

func (s Seen) has(m Moment) bool {
	if m.Log != "" {
		return m.Seq <= s.Logs[m.Log]
	}
	_, ok := slices.BinarySearch(s.Objects[m.Object.Kind], m.Object.ID)
	return ok
}

// shown is all that the view has, whether or not it is new.
func (v *View) shown() Seen {
	out := Seen{map[string]int64{}, map[string][]string{}}
	for _, m := range v.moments {
		if m.Log != "" {
			out.Logs[m.Log] = max(out.Logs[m.Log], m.Seq)
		} else {
			out.Objects[m.Object.Kind] = append(out.Objects[m.Object.Kind], m.Object.ID)
		}
	}
	for _, n := range v.notices {
		out.Objects["notice"] = append(out.Objects["notice"], n.key())
	}
	for kind, ids := range out.Objects {
		out.Objects[kind] = union(ids, nil)
	}
	return out
}

func (n Notice) key() string { return n.Source + "/" + n.ID }

func (v *View) global() Global {
	g := Global{Basis: v.Basis, Lanes: []Lane{}, Elsewhere: newLane()}
	at := map[Key]int{}
	works := map[Key][]Work{}
	for _, k := range v.order {
		n := v.nodes[k]
		if _, ok := at[n.lane]; !ok {
			at[n.lane] = len(g.Lanes)
			lane := newLane()
			lane.Node, lane.Label, lane.State = n.lane, v.nodes[n.lane].Label, v.nodes[n.lane].state
			g.Lanes = append(g.Lanes, lane)
		}
		works[n.lane] = append(works[n.lane], n.works...)
	}
	for k, i := range at {
		g.Lanes[i].Activity = activity(works[k])
	}
	// Each thing is in one lane, the one of its first node.
	of := func(nodes []Key) *Lane {
		if len(nodes) == 0 {
			return &g.Elsewhere
		}
		return &g.Lanes[at[v.nodes[nodes[0]].lane]]
	}
	for _, m := range v.news() {
		lane := of(m.Nodes)
		lane.News = append(lane.News, m)
	}
	for _, n := range v.notices {
		if m := (Moment{Nodes: n.Nodes, Object: Key{"notice", n.key()}}); n.Important && !v.wasSeen(m) {
			lane := of(n.Nodes)
			lane.Important = append(lane.Important, n)
		}
	}
	for _, x := range v.items {
		lane := of(x.Nodes)
		lane.Pending = append(lane.Pending, x.ID)
	}
	slices.SortFunc(g.Lanes, func(a, b Lane) int { return compare(a.Node, b.Node) })
	return g
}

func newLane() Lane {
	return Lane{Activity: Idle, News: []Moment{}, Important: []Notice{}, Pending: []string{}}
}

func snapshotFile(id string) string { return snapshotDir + "/" + id + ".json" }

func (t *Tree) keep(s snapshot) (string, error) {
	d, e := refs.Digest(s)
	if e != nil {
		return "", e
	}
	id := "view-" + d
	return id, t.locked(s.Study, func() error {
		if e := t.Root.MkdirAll(snapshotDir, 0700); e != nil {
			return e
		}
		// The time of the file says when it was last of use.
		now := time.Now()
		if e := t.Root.Chtimes(snapshotFile(id), now, now); !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if e := t.expire(s.Study, now); e != nil {
			return e
		}
		return fs.Publish(t.Root, snapshotFile(id), s, nil)
	})
}

// expire removes old snapshots of one study. The caller holds its lock.
func (t *Tree) expire(study refs.Study, now time.Time) error {
	names, e := fs.Names(t.Root, snapshotDir)
	if e != nil {
		return e
	}
	for _, name := range names {
		file := snapshotDir + "/" + name
		var s snapshot
		if i, e := t.Root.Lstat(file); e != nil || now.Sub(i.ModTime()) < snapshotAge || fs.Read(t.Root, file, &s) != nil || s.Study != study {
			continue
		}
		if e = t.Root.Remove(file); e != nil {
			return e
		}
	}
	return nil
}

// look completes a line that says what was viewed. The progress comes from the
// snapshot. A request cannot bring its own.
func (t *Tree) look(study refs.Study, x *Record, s state) error {
	var shown snapshot
	e := fs.Read(t.Root, snapshotFile(x.Snapshot), &shown)
	if errors.Is(e, os.ErrNotExist) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	d, e := refs.Digest(shown)
	if e != nil || "view-"+d != x.Snapshot {
		return ErrDamaged
	}
	if shown.Study != study {
		return refs.ErrStudy
	}
	if len(x.Scope) > 0 {
		v, e := t.Open(study)
		if e != nil {
			return e
		}
		for _, k := range x.Scope {
			if n := v.nodes[k]; n == nil || n.lane != k {
				return ErrNotFound
			}
		}
	}
	x.Seen = &Seen{shown.Seen.Logs, map[string][]string{}}
	for kind, ids := range shown.Seen.Objects {
		for _, id := range ids {
			if slices.ContainsFunc(x.lanes(), func(lane string) bool {
				_, ok := slices.BinarySearch(s.seen[lane].Objects[kind], id)
				return !ok
			}) {
				x.Seen.Objects[kind] = append(x.Seen.Objects[kind], id)
			}
		}
	}
	return nil
}
