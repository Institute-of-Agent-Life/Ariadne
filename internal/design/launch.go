package design

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Unit says to which assigned unit a person belongs. They are the same when
// people are assigned one by one.
type Unit struct {
	Observe string `json:"observe_unit"`
	Assign  string `json:"assign_unit"`
}

// Assignment is how the groups were drawn. Ratio follows the groups as the
// design lists them, and all groups are equal without it.
type Assignment struct {
	File  string    `json:"file"`
	Seed  [2]uint64 `json:"seed"`
	Unit  string    `json:"unit"`
	Ratio []int     `json:"ratio,omitempty"`
}

// Ethics is the state of a review as the researcher states it. The core does
// not judge whether one is needed.
type Ethics struct {
	State    string  `json:"state"`
	Document *string `json:"document_sha256"`
}

type SignedEthics struct {
	Ethics
	By refs.Actor `json:"by"`
}

// Launch is the list of what an experiment needs before it starts. Hashes bind
// the tables of units and groups.
type Launch struct {
	Design     refs.Ref          `json:"design"`
	Materials  []refs.Ref        `json:"materials"`
	Assignment Assignment        `json:"assignment"`
	Analysis   *refs.Ref         `json:"analysis"`
	Handling   string            `json:"handling"`
	Review     SignedEthics      `json:"review"`
	Missing    []string          `json:"missing"`
	Hashes     map[string]string `json:"hashes"`
}

type LaunchRequest struct {
	Head
	Design    refs.Ref   `json:"design"`
	Materials []refs.Ref `json:"materials"`
	Seed      [2]uint64  `json:"seed"`
	Unit      string     `json:"unit"`
	Ratio     []int      `json:"ratio"`
	Units     []Unit     `json:"units"`
	Analysis  *refs.Ref  `json:"analysis"`
	Handling  string     `json:"handling"`
	Review    Ethics     `json:"review"`
}

const (
	unitsFile    = "units.csv"
	groupsFile   = "assignment.csv"
	receivedFile = "received.csv"
	lostFile     = "attrition.csv"
)

// table is a CSV file with a header.
func table(header string, rows [][]string) ([]byte, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write(strings.Split(header, ","))
	err := w.WriteAll(rows)
	return b.Bytes(), err
}

// rows reads a CSV file with exactly these columns and one line for each key. The
// reader holds every line to the number of columns.
func rows(data []byte, header string, keys int) ([][]string, error) {
	all, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil || len(all) == 0 || !slices.Equal(all[0], strings.Split(header, ",")) {
		return nil, invalid(header)
	}
	seen := map[string]bool{}
	for _, row := range all[1:] {
		key := strings.Join(row[:keys], "\x00")
		if seen[key] || slices.ContainsFunc(row[:keys], blank) {
			return nil, invalid(strings.Join(row[:keys], ","))
		}
		seen[key] = true
	}
	return all[1:], nil
}

// Assign draws the group of every unit from a seed. The same units in the same
// order get the same groups again.
func Assign(units, groups []string, ratio []int, seed [2]uint64) ([][]string, error) {
	if !distinct(units) {
		return nil, invalid("units")
	}
	if !distinct(groups) || len(groups) < 2 {
		return nil, invalid("groups")
	}
	if ratio == nil {
		ratio = slices.Repeat([]int{1}, len(groups))
	}
	total := 0
	for _, r := range ratio {
		if r <= 0 || r > maxUnits {
			return nil, invalid("ratio")
		}
		total += r
	}
	if len(ratio) != len(groups) {
		return nil, invalid("ratio")
	}
	// The names decide who comes first, so that the order of the levels does not.
	places := make([]int, len(groups))
	for i := range places {
		places[i] = i
	}
	slices.SortFunc(places, func(a, b int) int { return cmp.Compare(groups[a], groups[b]) })
	draw, order := rand.NewPCG(seed[0], seed[1]), make([]int, len(units))
	keys := make([]uint64, len(units))
	for i := range units {
		order[i], keys[i] = i, draw.Uint64()
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(keys[a], keys[b]) })
	out := make([][]string, len(units))
	from, share := 0, 0
	for _, g := range places {
		share += ratio[g]
		to := share * len(units) / total
		if to == from {
			return nil, invalid("units") // a group would be empty
		}
		for _, i := range order[from:to] {
			out[i] = []string{units[i], groups[g]}
		}
		from = to
	}
	return out, nil
}

// teams lists the assigned units in the order of the table.
func teams(units []Unit) ([]string, error) {
	out, seen, people := []string{}, map[string]bool{}, map[string]bool{}
	for _, u := range units {
		if blank(u.Observe) || people[u.Observe] {
			return nil, invalid("units." + u.Observe)
		}
		people[u.Observe] = true
		if !seen[u.Assign] {
			seen[u.Assign], out = true, append(out, u.Assign)
		}
	}
	return out, nil
}

// SaveLaunch draws the groups and lists what is still missing. A complete list
// starts nothing and decides nothing.
func (s *Store) SaveLaunch(study refs.Study, by refs.Actor, q LaunchRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	var groups []string
	err := s.Read(study, func(r *Reader) error {
		d, err := r.Design(q.Design)
		if err != nil {
			return err
		}
		if a := d.Allocation; a != nil && (a.AssignUnit != q.Unit || !a.Nested && slices.ContainsFunc(q.Units, func(u Unit) bool { return u.Observe != u.Assign })) {
			return refuse("assigned_unit_differs")
		}
		layout, err := d.Layout()
		groups = layout.ids()
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	if blank(q.Unit) {
		return refs.Object{}, invalid("unit")
	}
	names, err := teams(q.Units)
	if err != nil {
		return refs.Object{}, err
	}
	drawn, err := Assign(names, groups, q.Ratio, q.Seed)
	if err != nil {
		return refs.Object{}, err
	}
	people := [][]string{}
	for _, u := range q.Units {
		people = append(people, []string{u.Observe, u.Assign})
	}
	hashes, err := s.keep(study, map[string]csvTable{unitsFile: {"observe_unit,assign_unit", people}, groupsFile: {"assign_unit,group", drawn}})
	if err != nil {
		return refs.Object{}, err
	}
	return s.put(study, by, q.Head, "launch", q, func(r *Reader) (any, error) {
		l := Launch{Design: q.Design, Materials: q.Materials, Assignment: Assignment{groupsFile, q.Seed, q.Unit, q.Ratio}, Analysis: q.Analysis,
			Handling: q.Handling, Review: SignedEthics{q.Review, by}, Missing: []string{}, Hashes: hashes}
		return l, r.missing(&l, len(q.Units), len(names))
	})
}

type csvTable struct {
	header string
	rows   [][]string
}

func (s *Store) keep(study refs.Study, files map[string]csvTable) (map[string]string, error) {
	out := map[string]string{}
	for name, t := range files {
		data, err := table(t.header, t.rows)
		if err != nil {
			return nil, err
		}
		out[name] = fs.Hash(data)
		if err = s.Journal.Keep(study, "files/"+out[name], data); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// kept reads a table that a launch or an exposure is bound to.
func (s *Store) kept(study refs.Study, sha, header string) ([][]string, error) {
	if !digest(sha) {
		return nil, refs.ErrDamaged
	}
	data, err := s.Journal.Kept(study, "files/"+sha)
	if err != nil {
		return nil, err
	}
	if fs.Hash(data) != sha {
		return nil, refs.ErrDigest
	}
	return rows(data, header, 1)
}

// missing lists what the launch lacks. The size that was decided is a number of
// people, so the list of units has to hold exactly as many.
func (r *Reader) missing(l *Launch, people, units int) error {
	lack := func(ok bool, code string) {
		if !ok {
			l.Missing = append(l.Missing, code)
		}
	}
	d, err := r.Design(l.Design)
	if err != nil {
		return err
	}
	if l.Materials == nil {
		l.Materials = []refs.Ref{}
	}
	for _, m := range l.Materials {
		if _, err := r.Material(m); err != nil {
			return err
		}
	}
	layout, err := d.Layout()
	if err != nil {
		return err
	}
	lack(len(d.Gaps) == 0, "design")
	lack(d.PlannedN != nil && *d.PlannedN == people, "planned_n")
	a := d.Allocation
	lack(a == nil || (a.NAssign == nil || *a.NAssign == units) && (a.NObserve == nil || *a.NObserve == people), "allocation")
	lack(!slices.ContainsFunc(layout.Kept(), func(g Group) bool { return g.Material == nil || !slices.Contains(l.Materials, *g.Material) }), "materials")
	lack(l.Analysis != nil, "analysis")
	if l.Analysis != nil {
		a, err := r.Analysis(*l.Analysis)
		if err != nil {
			return err
		}
		if a.Design == nil || *a.Design != l.Design {
			return refuse("analysis_of_another_design")
		}
		m, err := a.template()
		if err != nil {
			return err
		}
		scripts := 0
		for _, f := range m.Files {
			if f.Role == "script" {
				scripts++
			}
		}
		lack(scripts > 0, "scripts")
	}
	lack(!blank(l.Handling), "handling")
	if !one(l.Review.State, "not_needed", "pending", "approved") || l.Review.Document != nil && !digest(*l.Review.Document) {
		return invalid("review")
	}
	lack(l.Review.State != "pending" && (l.Review.State != "approved" || l.Review.Document != nil), "review")
	return nil
}

const (
	Recruit = "recruit"
	Pay     = "pay"
)

type Action struct {
	Action       string `json:"action"`
	Scope        string `json:"scope"`
	AmountMicros int64  `json:"amount_micros"`
}

type ActionRequest struct {
	RequestID string   `json:"request_id"`
	Launch    refs.Ref `json:"launch"`
	Action
	Reason     string  `json:"reason"`
	Supersedes *string `json:"supersedes"`
}

// Decide records that the researcher decided to recruit or to pay. Neither
// follows from the other, nor from a complete list. Nothing is carried out.
func (s *Store) Decide(study refs.Study, by refs.Actor, q ActionRequest) (refs.Object, error) {
	switch {
	case !by.IsResearcher():
		return refs.Object{}, refs.ErrIdentity
	case !one(q.Action.Action, Recruit, Pay):
		return refs.Object{}, invalid("action")
	case blank(q.Scope), q.AmountMicros < 0, blank(q.Reason):
		return refs.Object{}, invalid("scope, amount_micros, reason")
	}
	value, err := json.Marshal(q.Action)
	if err != nil {
		return refs.Object{}, err
	}
	r, err := s.write(study, by, q.RequestID, q.Action.Action, q, func(r *Reader, tx *refs.Tx) error {
		last, err := r.Latest("launch", q.Launch.ID)
		if err == nil && q.Launch.Kind == "launch" && last.Ref.Version != q.Launch.Version {
			err = &refs.Stale{Latest: last}
		}
		if err == nil {
			_, err = r.Launch(q.Launch)
		}
		if err != nil {
			return err
		}
		_, err = tx.Decide(refs.Decision{Kind: q.Action.Action, Target: q.Launch, Value: value, Reason: q.Reason, Supersedes: q.Supersedes}, nil)
		return err
	})
	if err != nil {
		return refs.Object{}, err
	}
	return r.Decisions[0], nil
}

// Decided is a standing decision. Current is false when the list has changed
// since.
type Decided struct {
	refs.Decided
	Current bool `json:"current"`
}

type LaunchPage struct {
	Launch    Launch         `json:"launch"`
	Complete  bool           `json:"complete"`
	NAssign   int            `json:"n_assign"`
	NObserve  int            `json:"n_observe"`
	Groups    map[string]int `json:"groups"`
	Decisions []Decided      `json:"decisions"`
	Notice    Note           `json:"notice"`
}

// LaunchPage shows a launch list with the decisions about it.
func (s *Store) LaunchPage(launch refs.Ref) (LaunchPage, error) {
	out := LaunchPage{Groups: map[string]int{}, Decisions: []Decided{}, Notice: note("not_executed", "")}
	err := s.Read(launch.Study, func(r *Reader) (err error) {
		if out.Launch, err = r.Launch(launch); err != nil {
			return err
		}
		for _, action := range []string{Recruit, Pay} {
			d, err := r.Standing(action, launch, nil)
			if err != nil {
				return err
			}
			if d != nil {
				out.Decisions = append(out.Decisions, Decided{*d, d.Target == launch})
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	units, groups, err := s.assignment(launch.Study, out.Launch)
	if err != nil {
		return out, err
	}
	out.Complete, out.NObserve, out.NAssign = len(out.Launch.Missing) == 0, len(units), len(groups)
	for _, g := range groups {
		out.Groups[g]++
	}
	return out, nil
}

func (s *Store) assignment(study refs.Study, l Launch) ([]Unit, map[string]string, error) {
	people, err := s.kept(study, l.Hashes[unitsFile], "observe_unit,assign_unit")
	if err != nil {
		return nil, nil, err
	}
	drawn, err := s.kept(study, l.Hashes[groupsFile], "assign_unit,group")
	if err != nil {
		return nil, nil, err
	}
	units, groups := []Unit{}, map[string]string{}
	for _, row := range people {
		units = append(units, Unit{row[0], row[1]})
	}
	for _, row := range drawn {
		groups[row[0]] = row[1]
	}
	return units, groups, nil
}
