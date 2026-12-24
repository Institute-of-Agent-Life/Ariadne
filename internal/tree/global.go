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
	Node       Key      `json:"node"`
	Label      string   `json:"label"`
	State      string   `json:"state"`
	Unverified string   `json:"unverified"` // why the state may be another one
	Activity   string   `json:"activity"`
	News       []Moment `json:"news"`
	Important  []Notice `json:"important"`
	Pending    []string `json:"pending"` // ids of items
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

// snapshot is what one global view showed, all together and in each lane.
// Looking at the same again gives the same snapshot.
type snapshot struct {
	Study refs.Study `json:"study"`
	Seen  Seen       `json:"seen"`
	// Lanes has every lane that was shown. Nothing is in more than one.
	Lanes map[string]Seen `json:"lanes"`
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
	id, e := t.keep(v.shown())
	g.SnapshotID = &id
	return g, e
}

// news is what counts as new and was not seen.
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
		if !v.state.seen.has(m) {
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

func (s Seen) has(m Moment) bool {
	if m.Log != "" {
		_, ok := slices.BinarySearch(s.Events[m.Log], m.Seq)
		return ok || m.Seq <= s.Logs[m.Log]
	}
	_, ok := slices.BinarySearch(s.Objects[m.Object.Kind], m.Object.ID)
	return ok
}

// home is the lane that shows something about these nodes: the one of the first.
// What is about none is shown elsewhere.
func (v *View) home(nodes []Key) (Key, bool) {
	if len(nodes) == 0 {
		return Key{}, false
	}
	return v.nodes[nodes[0]].lane, true
}

// shown is all that the view has and that was not seen before. A log is covered up
// to its last number only for who looked at everything, and not past an event that
// nobody can judge yet. Behind that one, and in one lane, each event counts by
// itself, since what was not shown can have a lower number.
func (v *View) shown() snapshot {
	out := snapshot{v.Study, newSeen(), map[string]Seen{}}
	for _, n := range v.nodes {
		out.Lanes[n.lane.String()] = newSeen()
	}
	add := func(nodes []Key, m Moment) {
		if v.state.seen.has(m) {
			return
		}
		to := []Seen{out.Seen}
		if lane, ok := v.home(nodes); ok {
			to = append(to, out.Lanes[lane.String()])
		}
		for i, s := range to {
			switch {
			case m.Log == "":
				s.Objects[m.Object.Kind] = append(s.Objects[m.Object.Kind], m.Object.ID)
			case i == 0 && !v.behind(m):
				s.Logs[m.Log] = max(s.Logs[m.Log], m.Seq)
			case events[m.Event]:
				s.Events[m.Log] = append(s.Events[m.Log], m.Seq)
			}
		}
	}
	for _, m := range v.moments {
		add(m.Nodes, m)
	}
	for _, n := range v.notices {
		if n.Important {
			add(n.Nodes, n.moment())
		}
	}
	out.Seen = newSeen().with(out.Seen)
	for lane, s := range out.Lanes {
		out.Lanes[lane] = newSeen().with(s)
	}
	return out
}

// behind says whether an event comes after one that nobody can judge yet, or is it.
func (v *View) behind(m Moment) bool {
	first, ok := v.undecided[m.Log]
	return ok && m.Seq >= first
}

func (n Notice) moment() Moment {
	return Moment{Nodes: n.Nodes, Object: Key{"notice", n.Source + "/" + n.ID}}
}

func (v *View) global() Global {
	g := Global{Basis: v.basis(v.sight()), Lanes: []Lane{}, Elsewhere: newLane()}
	at := map[Key]int{}
	works := map[Key][]Work{}
	for _, k := range v.order {
		n := v.nodes[k]
		if _, ok := at[n.lane]; !ok {
			at[n.lane] = len(g.Lanes)
			lane := newLane()
			of := v.nodes[n.lane]
			lane.Node, lane.Label, lane.State, lane.Unverified = n.lane, of.Label, of.state, v.unverified(of)
			g.Lanes = append(g.Lanes, lane)
		}
		works[n.lane] = append(works[n.lane], n.works...)
	}
	for k, i := range at {
		g.Lanes[i].Activity = activity(works[k])
	}
	of := func(nodes []Key) *Lane {
		if lane, ok := v.home(nodes); ok {
			return &g.Lanes[at[lane]]
		}
		return &g.Elsewhere
	}
	for _, m := range v.news() {
		lane := of(m.Nodes)
		lane.News = append(lane.News, m)
	}
	for _, n := range v.notices {
		if n.Important && !v.state.seen.has(n.moment()) {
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
		// The time of the file says when it was last of use. One that was changed
		// on disk is made again, since its name says what has to be in it.
		now := time.Now()
		if _, e := t.snapshot(id); e == nil {
			return t.Root.Chtimes(snapshotFile(id), now, now)
		} else if errors.Is(e, ErrDamaged) {
			e = t.Root.Remove(snapshotFile(id))
			if e != nil {
				return e
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if e := t.expire(s.Study, now); e != nil {
			return e
		}
		// Only a crash leaves this behind while nobody else has the lock.
		if e := t.Root.Remove(snapshotDir + "/.tmp-" + id + ".json"); e != nil && !errors.Is(e, os.ErrNotExist) {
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

func (t *Tree) snapshot(id string) (snapshot, error) {
	var s snapshot
	if e := fs.Read(t.Root, snapshotFile(id), &s); e != nil {
		return s, e
	}
	if d, e := refs.Digest(s); e != nil || "view-"+d != id {
		return s, ErrDamaged
	}
	return s, nil
}

// look completes a line that says what was viewed. The progress comes from the
// snapshot. A request cannot bring its own.
func (t *Tree) look(study refs.Study, x *Record, s state) error {
	shown, e := t.snapshot(x.Snapshot)
	if errors.Is(e, os.ErrNotExist) {
		return ErrNotFound
	} else if e != nil {
		return e
	}
	if shown.Study != study {
		return refs.ErrStudy
	}
	all := shown.Seen
	if len(x.Scope) > 0 {
		all = newSeen()
	}
	for _, k := range x.Scope {
		lane, ok := shown.Lanes[k.String()]
		if !ok {
			return ErrNotFound
		}
		all = all.with(lane)
	}
	x.Seen = &Seen{all.Logs, map[string][]int64{}, map[string][]string{}}
	for log, list := range all.Events {
		for _, seq := range list {
			if !s.seen.has(Moment{Log: log, Seq: seq}) {
				x.Seen.Events[log] = append(x.Seen.Events[log], seq)
			}
		}
	}
	for kind, ids := range all.Objects {
		for _, id := range ids {
			if !s.seen.has(Moment{Object: Key{kind, id}}) {
				x.Seen.Objects[kind] = append(x.Seen.Objects[kind], id)
			}
		}
	}
	return nil
}
