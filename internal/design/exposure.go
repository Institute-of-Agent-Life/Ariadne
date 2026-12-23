package design

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Receipt says what an assigned unit actually got. An empty group means that
// it got nothing.
type Receipt struct {
	Assign   string `json:"assign_unit"`
	Received string `json:"received"`
	At       string `json:"at"`
	Reason   string `json:"reason"`
}

// Loss says when a person was lost.
type Loss struct {
	Observe string `json:"observe_unit"`
	Stage   string `json:"stage"`
	Reason  string `json:"reason"`
}

// Received binds what happened to a launch list and a version of the protocol.
// It holds no result.
type Received struct {
	Launch          refs.Ref          `json:"launch"`
	ProtocolVersion int               `json:"protocol_version"`
	Hashes          map[string]string `json:"hashes"`
}

type ReceivedRequest struct {
	RequestID       string    `json:"request_id"`
	BaseVersion     int       `json:"base_version"`
	Launch          refs.Ref  `json:"launch"`
	ProtocolVersion int       `json:"protocol_version"`
	Received        []Receipt `json:"received"`
	Attrition       []Loss    `json:"attrition"`
}

// SaveReceived stores what each unit got. Its keys are those of the launch
// list, each exactly once.
func (s *Store) SaveReceived(study refs.Study, by refs.Actor, q ReceivedRequest) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if q.ProtocolVersion < 1 {
		return refs.Object{}, invalid("protocol_version")
	}
	var l Launch
	err := s.Read(study, func(r *Reader) (err error) { l, err = r.Launch(q.Launch); return err })
	if err != nil {
		return refs.Object{}, err
	}
	units, groups, err := s.assignment(study, l)
	if err != nil {
		return refs.Object{}, err
	}
	got, err := receipts(q.Received, groups)
	if err != nil {
		return refs.Object{}, err
	}
	lost, err := losses(q.Attrition, units)
	if err != nil {
		return refs.Object{}, err
	}
	hashes, err := s.keep(study, map[string]csvTable{receivedFile: {receivedHeader, got}, lostFile: {lostHeader, lost}})
	if err != nil {
		return refs.Object{}, err
	}
	h := Head{RequestID: q.RequestID, ID: l.Design.ID, BaseVersion: q.BaseVersion}
	return s.put(study, by, h, "received", q, func(*Reader) (any, error) {
		return Received{q.Launch, q.ProtocolVersion, hashes}, nil
	})
}

const (
	receivedHeader = "assign_unit,received,at,reason"
	lostHeader     = "observe_unit,stage,reason"
)

func receipts(list []Receipt, groups map[string]string) ([][]string, error) {
	out, seen := [][]string{}, map[string]bool{}
	names := map[string]bool{}
	for _, g := range groups {
		names[g] = true
	}
	for _, x := range list {
		group, ok := groups[x.Assign]
		_, err := time.Parse(time.RFC3339, x.At)
		nothing := x.Received == "" && x.At == ""
		if !ok || seen[x.Assign] || !nothing && (!names[x.Received] || err != nil || !strings.HasSuffix(x.At, "Z")) || (x.Received != group) == blank(x.Reason) {
			return nil, invalid("received." + x.Assign)
		}
		seen[x.Assign] = true
		out = append(out, []string{x.Assign, x.Received, x.At, x.Reason})
	}
	if len(seen) != len(groups) {
		return nil, invalid("received")
	}
	return out, nil
}

func losses(list []Loss, units []Unit) ([][]string, error) {
	out, open := [][]string{}, map[string]bool{}
	for _, u := range units {
		open[u.Observe] = true
	}
	for _, x := range list {
		if !open[x.Observe] || !one(x.Stage, "none", "before_treatment", "after_treatment") || (x.Stage == "none") != blank(x.Reason) {
			return nil, invalid("attrition." + x.Observe)
		}
		delete(open, x.Observe)
		out = append(out, []string{x.Observe, x.Stage, x.Reason})
	}
	if len(open) > 0 {
		return nil, invalid("attrition")
	}
	return out, nil
}

// Assigned is who was assigned to what, and what they got.
type Assigned struct {
	Units    []Unit
	Groups   map[string]string
	Received []Receipt
	Lost     []Loss
}

// Assigned reads the tables behind an exposure.
func (s *Store) Assigned(received refs.Ref) (Assigned, error) {
	var a Assigned
	var x Received
	var l Launch
	err := s.Read(received.Study, func(r *Reader) (err error) {
		if x, err = r.Received(received); err == nil {
			l, err = r.Launch(x.Launch)
		}
		return err
	})
	if err != nil {
		return a, err
	}
	if a.Units, a.Groups, err = s.assignment(received.Study, l); err != nil {
		return a, err
	}
	got, err := s.kept(received.Study, x.Hashes[receivedFile], receivedHeader)
	if err != nil {
		return a, err
	}
	for _, r := range got {
		a.Received = append(a.Received, Receipt{r[0], r[1], r[2], r[3]})
	}
	lost, err := s.kept(received.Study, x.Hashes[lostFile], lostHeader)
	for _, r := range lost {
		if r[1] != "none" {
			a.Lost = append(a.Lost, Loss{r[0], r[1], r[2]})
		}
	}
	return a, err
}

// Rule is what decides the population. Excluded comes from the rules that were
// fixed before assignment. Claimed is what a report says it left out, and
// changes nothing.
type Rule struct {
	Excluded       []string
	Claimed        []string
	Missing        string
	OutcomeMissing []string
}

// Row is one line of the table that a report has to match.
type Row struct {
	Observe        string `json:"observe_unit"`
	Group          string `json:"group"`
	Included       bool   `json:"included"`
	ExcludedBy     string `json:"excluded_by"`
	OutcomeMissing bool   `json:"outcome_missing"`
	Imputed        bool   `json:"imputed"`
}

type Deviation struct {
	Receipt
	Assigned string `json:"assigned"`
}

// Population is derived by the core. Nobody can mark a person as left out.
type Population struct {
	Rows        []Row       `json:"rows"`
	ITT         []string    `json:"itt"`
	PerProtocol []string    `json:"per_protocol"`
	Complete    []string    `json:"complete"`
	Imputed     []string    `json:"imputed"`
	Deviations  []Deviation `json:"deviations"`
	Lost        []Loss      `json:"lost"`
	Ignored     []Note      `json:"ignored"`
}

func (a Assigned) Population(q Rule) (Population, error) {
	p := Population{Rows: []Row{}, ITT: []string{}, PerProtocol: []string{}, Complete: []string{}, Imputed: []string{},
		Deviations: []Deviation{}, Lost: append([]Loss{}, a.Lost...), Ignored: []Note{}}
	if !one(q.Missing, CompleteCase, Impute) {
		return p, invalid("missing")
	}
	people := map[string]bool{}
	for _, u := range a.Units {
		people[u.Observe] = true
	}
	for _, list := range [][]string{q.Excluded, q.OutcomeMissing} {
		if i := slices.IndexFunc(list, func(k string) bool { return !people[k] }); i >= 0 {
			return p, invalid("observe_unit." + list[i])
		}
	}
	complied := map[string]bool{}
	for _, r := range a.Received {
		if complied[r.Assign] = r.Received == a.Groups[r.Assign]; !complied[r.Assign] {
			p.Deviations = append(p.Deviations, Deviation{r, a.Groups[r.Assign]})
		}
	}
	excluded, gone := set(q.Excluded), set(q.OutcomeMissing)
	for _, u := range a.Units {
		row := Row{Observe: u.Observe, Group: a.Groups[u.Assign], OutcomeMissing: gone[u.Observe]}
		if excluded[u.Observe] {
			row.ExcludedBy = "rule"
			p.Rows = append(p.Rows, row)
			continue
		}
		p.ITT = append(p.ITT, u.Observe)
		if complied[u.Assign] {
			p.PerProtocol = append(p.PerProtocol, u.Observe)
		}
		row.Imputed = row.OutcomeMissing && q.Missing == Impute
		switch row.Included = !row.OutcomeMissing || row.Imputed; {
		case row.Imputed:
			p.Imputed = append(p.Imputed, u.Observe)
		case row.OutcomeMissing:
			row.ExcludedBy = "missing"
		default:
			p.Complete = append(p.Complete, u.Observe)
		}
		p.Rows = append(p.Rows, row)
	}
	for _, k := range q.Claimed {
		if !excluded[k] {
			p.Ignored = append(p.Ignored, note("exclusion_ignored", k))
		}
	}
	return p, nil
}

func set(list []string) map[string]bool {
	out := map[string]bool{}
	for _, x := range list {
		out[x] = true
	}
	return out
}

// Supplement groups people by what they got. It cannot be the main comparison.
type Supplement struct {
	Rows  []Row `json:"rows"`
	Label Note  `json:"label"`
}

func (a Assigned) AsReceived(p Population) Supplement {
	got, team := map[string]string{}, map[string]string{}
	for _, r := range a.Received {
		got[r.Assign] = r.Received
	}
	for _, u := range a.Units {
		team[u.Observe] = u.Assign
	}
	out := Supplement{Rows: slices.Clone(p.Rows), Label: note("not_randomized", "")}
	for i := range out.Rows {
		out.Rows[i].Group = got[team[out.Rows[i].Observe]]
	}
	return out
}

// Imputation is how missing outcomes were drawn.
type Imputation struct {
	Seed  int64 `json:"seed"`
	Draws int   `json:"draws"`
}

// Submission is what a report says about its population.
type Submission struct {
	Population  []byte
	Imputations []byte
	Config      *Imputation
}

// NotAsAssigned lists the people whose line differs from the assignment. Such a
// report cannot be the main comparison.
type NotAsAssigned struct {
	Units []string `json:"units"`
}

func (e *NotAsAssigned) Error() string {
	return fmt.Sprintf("primary_not_as_assigned：主要比较没有按原分组进行（%s）", strings.Join(e.Units, "、"))
}

// Check compares the table of a report with this one, person by person. Equal
// totals are not enough.
func (p Population) Check(s Submission) error {
	lines, err := rows(s.Population, "observe_unit,group,included,excluded_by,outcome_missing,imputed", 1)
	if err != nil {
		return err
	}
	open := map[string][]string{}
	bit := map[bool]string{true: "1", false: "0"}
	for _, r := range p.Rows {
		open[r.Observe] = []string{r.Observe, r.Group, bit[r.Included], r.ExcludedBy, bit[r.OutcomeMissing], bit[r.Imputed]}
	}
	wrong := []string{}
	for _, line := range lines {
		if !slices.Equal(open[line[0]], line) {
			wrong = append(wrong, line[0])
		}
		delete(open, line[0])
	}
	for k := range open {
		wrong = append(wrong, k)
	}
	if wrong = append(wrong, p.imputations(s)...); len(wrong) > 0 {
		slices.Sort(wrong)
		return &NotAsAssigned{slices.Compact(wrong)}
	}
	return nil
}

// imputations names the people whose draws are missing, repeated or unusable.
func (p Population) imputations(s Submission) []string {
	if s.Config == nil && s.Imputations == nil && len(p.Imputed) == 0 {
		return nil
	}
	if s.Config == nil || s.Config.Draws < 1 || s.Config.Draws > maxUnits {
		return []string{"imputations.csv"}
	}
	lines, err := rows(s.Imputations, "observe_unit,draw,value", 2)
	if err != nil {
		return []string{"imputations.csv"}
	}
	count, wrong, imputed := map[string]int{}, []string{}, set(p.Imputed)
	for _, line := range lines {
		draw, err := strconv.Atoi(line[1])
		_, ok := exact(json.Number(line[2]))
		if err != nil || strconv.Itoa(draw) != line[1] || draw < 1 || draw > s.Config.Draws || !ok || !imputed[line[0]] {
			wrong = append(wrong, line[0])
		}
		count[line[0]]++
	}
	for _, k := range p.Imputed {
		if count[k] != s.Config.Draws {
			wrong = append(wrong, k)
		}
	}
	return wrong
}
