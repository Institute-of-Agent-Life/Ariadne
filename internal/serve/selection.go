package serve

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

const schema = "ariadne.selection/v1"

var (
	requestPattern = regexp.MustCompile("^[a-fA-F0-9]{32}$")
	idPattern      = regexp.MustCompile("^sel-[a-f0-9]{32}$")
	hashPattern    = regexp.MustCompile("^[a-f0-9]{64}$")
)

type pick struct {
	Run    string `json:"run"`
	Record string `json:"record"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
}
type createRequest struct {
	RequestID string          `json:"request_id"`
	Context   lineage.Context `json:"context"`
	Items     []pick          `json:"items"`
	Note      string          `json:"note"`
}
type selected struct {
	pick
	Text         string         `json:"text"`
	RecordSHA256 string         `json:"record_sha256"`
	Source       *string        `json:"source"`
	RuleVersion  *string        `json:"rule_version"`
	LabelVersion *string        `json:"label_version"`
	Unit         *string        `json:"unit"`
	State        string         `json:"state"`
	PathUp       []lineage.Step `json:"path_up"`
	Stop         *lineage.Stop  `json:"stop"`
	SavedPathUp  []lineage.Step `json:"saved_path_up,omitempty"`
	Verified     *bool          `json:"verified,omitempty"`
}
type selection struct {
	Schema    string          `json:"schema"`
	ID        string          `json:"id"`
	CreatedAt string          `json:"created_at"`
	Context   lineage.Context `json:"context"`
	Question  string          `json:"question"`
	RequestID string          `json:"request_id"`
	Synthetic *bool           `json:"synthetic"` // unsaid is not the same as real
	Items     []selected      `json:"items"`
	Note      string          `json:"note"`
	Status    string          `json:"status"`
}

func digest(text string) string              { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
func selectionID(run, request string) string { return "sel-" + digest(run + "\n" + request)[:32] }

func validContext(c lineage.Context) bool {
	if c.Study == "" || c.Branch == "" || !validName(c.Run) || c.Object.ID == "" || c.Sample == nil || c.Anchor != nil && c.Anchor.Term == "" {
		return false
	}
	if c.Time != nil {
		for _, s := range []string{c.Time.From, c.Time.To} {
			if _, err := time.Parse("2006-01", s); err != nil {
				return false
			}
		}
	}
	switch c.Object.Kind {
	case "run", "coefficient", "theory_node", "theory_edge", "flow_node", "unit", "record", "selection":
	default:
		return false
	}
	return c.Map == "tree" || c.Map == "flow" || c.Map == "theory"
}

func (c createRequest) valid() bool {
	if !requestPattern.MatchString(c.RequestID) || !validContext(c.Context) || len(c.Items) < 1 || len(c.Items) > 20 {
		return false
	}
	for _, p := range c.Items {
		if p.Run != c.Context.Run || p.Record == "" || p.Start < 0 || p.End <= p.Start {
			return false
		}
	}
	return true
}

func (s *selection) request() createRequest {
	c := createRequest{RequestID: s.RequestID, Context: s.Context, Note: s.Note}
	for _, item := range s.Items {
		c.Items = append(c.Items, item.pick)
	}
	return c
}

// Validate the stored snapshot independently of the current run, which may
// have been moved or become unverifiable since the user saved the selection.
func (s *selection) valid(id string) bool {
	if s.Schema != schema || s.ID != id || selectionID(s.Context.Run, s.RequestID) != id || s.Question == "" || s.Synthetic == nil || !s.request().valid() {
		return false
	}
	if _, err := time.Parse(time.RFC3339Nano, s.CreatedAt); err != nil {
		return false
	}
	for _, item := range s.Items {
		if !hashPattern.MatchString(item.RecordSHA256) || utf8.RuneCountInString(item.Text) != item.End-item.Start ||
			item.Verified != nil || item.SavedPathUp != nil || item.Unit == nil || *item.Unit == "" ||
			len(item.PathUp) == 0 || item.PathUp[0].Level != "record" || item.PathUp[0].ID != item.Record {
			return false
		}
		levels := [...]string{"record", "membership", "unit", "coefficient"}
		for n, step := range item.PathUp {
			if n >= len(levels) || step.Level != levels[n] || step.ID == "" || step.Label == "" ||
				n == 1 && step.ID != item.Record || n == 2 && step.ID != *item.Unit {
				return false
			}
		}
		if item.State == "ok" {
			if item.Stop != nil || len(item.PathUp) != len(levels) {
				return false
			}
		} else {
			stop := item.Stop
			last := item.PathUp[len(item.PathUp)-1]
			if item.State != "path_blocked" || stop == nil || last.Level == "coefficient" ||
				stop.At.Level != last.Level || stop.At.ID != last.ID || stop.Level == "" || len(stop.Keys) == 0 || stop.Detail == "" {
				return false
			}
			switch stop.Reason {
			case "missing_level", "missing_column", "invalid_value", "unresolved_key", "conflict":
			default:
				return false
			}
		}
	}
	return s.Status == s.status()
}

// The order encodes priority within an eligible run.
func (s *selection) status() string {
	priority := []string{"ok", "path_blocked", "text_changed", "source_missing"}
	worst := 0
	for _, item := range s.Items {
		worst = max(worst, slices.Index(priority, item.State))
	}
	return priority[worst]
}

type evidence interface {
	Record(string) (*lineage.Record, error)
}

func (a *api) records(r *lineage.Run) evidence {
	if a.reader != nil {
		return a.reader(r)
	}
	return r
}

func (i *selected) update(record *lineage.Record) {
	i.PathUp = record.PathUp
	i.Stop = record.Stop
	i.State = "ok"
	if record.Stop != nil || len(i.PathUp) == 0 || i.PathUp[len(i.PathUp)-1].Level != "coefficient" {
		i.State = "path_blocked"
		// A known non-sampled unit has a resolved unit link but no sample key.
		if i.Stop == nil && record.Status == "not_in_sample" && record.Unit != nil {
			i.Stop = &lineage.Stop{
				At: lineage.At{Level: "unit", ID: *record.Unit}, Level: "sample", Reason: "unresolved_key",
				Keys: []string{*record.Unit}, Detail: "该单位未入样",
				Versions: lineage.Versions{Source: i.Source, RuleVersion: i.RuleVersion, LabelVersion: i.LabelVersion},
			}
		}
	}
}

func (a *api) create(w http.ResponseWriter, data []byte) {
	var c createRequest
	if !decode(data, &c) || !c.valid() {
		failure(w, lineage.ErrBadRequest)
		return
	}
	run, err := a.openRun(c.Context.Run)
	if err != nil || !run.Eligibility.OK() || c.Context.Study != run.Declaration.Study.ID || c.Context.Branch != run.Declaration.Branch.ID {
		reject(w, 400, "bad_request", "选区的运行不合格或研究、分支不匹配", nil)
		return
	}
	s := &selection{
		Schema: schema, ID: selectionID(run.ID, c.RequestID), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Context: c.Context, Question: run.Declaration.Study.Question, RequestID: c.RequestID,
		Synthetic: &run.Declaration.Synthetic, Note: c.Note,
	}
	reader := a.records(run)
	for _, p := range c.Items {
		rec, err := reader.Record(p.Record)
		if err != nil || rec.Text == nil || p.End > utf8.RuneCountInString(*rec.Text) {
			reject(w, 400, "bad_request", "选区记录无法核实或文字范围无效", nil)
			return
		}
		item := selected{pick: p, Text: string([]rune(*rec.Text)[p.Start:p.End]), RecordSHA256: digest(*rec.Text), Source: rec.Source, Unit: rec.Unit}
		if m := rec.Membership; m != nil {
			item.RuleVersion = m.RuleVersion
			item.LabelVersion = m.LabelVersion
		}
		item.update(rec)
		s.Items = append(s.Items, item)
	}
	s.Status = s.status()
	saved, status, err := a.store.publish(s)
	if err != nil {
		failure(w, err)
		return
	}
	reply(w, status, saved)
}

// belongs reports whether the selection was made in this run, which has to be
// an eligible one.
func (s *selection) belongs(run *lineage.Run) bool {
	d := run.Declaration
	return s.Context.Run == run.ID && s.Context.Study == d.Study.ID && s.Context.Branch == d.Branch.ID && *s.Synthetic == d.Synthetic
}

// Refresh only this response. Saved excerpts and metadata are never rewritten.
func (a *api) refresh(s *selection) error {
	run, err := a.openRun(s.Context.Run)
	if err != nil || !run.Eligibility.OK() || !s.belongs(run) {
		s.Status = "run_unverifiable"
		if errors.Is(err, lineage.ErrNotFound) {
			s.Status = "run_missing"
		}
		for i := range s.Items {
			item := &s.Items[i]
			item.SavedPathUp, item.PathUp = item.PathUp, nil
			item.Verified = new(bool)
		}
		return nil
	}
	return a.refreshItems(s, run)
}

func (a *api) refreshItems(s *selection, run *lineage.Run) error {
	reader := a.records(run)
	for i := range s.Items {
		item := &s.Items[i]
		v, err := reader.Record(item.Record)
		switch {
		case err != nil || v.Text == nil:
			item.State = "source_missing"
			item.PathUp = nil
			item.Stop = nil
			if v != nil {
				item.Stop = v.Stop
			}
		case digest(*v.Text) != item.RecordSHA256:
			item.State = "text_changed"
			item.PathUp = nil
			item.Stop = nil
		default:
			// The stored range is nonempty and ordered. Only a matching
			// original can establish its upper bound and exact excerpt.
			text := []rune(*v.Text)
			if item.End > len(text) || string(text[item.Start:item.End]) != item.Text {
				return errDamaged
			}
			item.update(v)
		}
	}
	s.Status = s.status()
	return nil
}

// The current record alone cannot verify a saved excerpt if its source
// disappeared or changed. Report every blocked item, regardless of order.
func (s *selection) blockedLocation(ctx lineage.Context) lineage.Location {
	l := lineage.Location{Context: ctx, Back: ctx, Highlight: []string{ctx.Run}, Candidates: []lineage.Candidate{}}
	l.Context.Map = "tree"
	l.Context.Object = lineage.Object{Kind: "run", ID: ctx.Run}
	for _, item := range s.Items {
		if item.State == "ok" {
			continue
		}
		detail := "无法核实原始记录"
		if item.State == "text_changed" {
			detail = "原文已改变"
		} else if item.Stop != nil {
			detail = item.Stop.Detail
		}
		l.Missing = append(l.Missing, lineage.Missing{Relation: "path_up", Detail: item.Record + "：" + detail, Actions: []string{"检查原始记录与来源映射"}})
	}
	return l
}

func (a *api) get(w http.ResponseWriter, id string) {
	s, err := a.store.read(id)
	if err != nil {
		failure(w, err)
		return
	}
	if err := a.refresh(s); err != nil {
		failure(w, err)
		return
	}
	reply(w, 200, s)
}

type damaged struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

func (a *api) list(w http.ResponseWriter) {
	selections, damages, err := a.store.list()
	if err != nil {
		failure(w, err)
		return
	}
	valid := selections[:0]
	for _, s := range selections {
		if err := a.refresh(s); err != nil {
			damages = append(damages, damaged{s.ID, err.Error()})
			continue
		}
		valid = append(valid, s)
	}
	reply(w, 200, map[string]any{"selections": valid, "damaged": damages})
}
