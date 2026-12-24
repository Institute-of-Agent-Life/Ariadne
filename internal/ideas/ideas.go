// Package ideas collects what the researcher noted in a Yuki conversation. It
// only reads there, and its drafts change no grant, decision or job.
package ideas

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/yuki"
)

// Source is known to the connector. No message can state it.
type Source struct {
	Origin       string `json:"origin"`
	Entry        string `json:"binding_id"`
	Conversation string `json:"conversation_id"`
	Event        string `json:"event_id"`
}

// Target is what a message points at. No message says whether the study is
// synthetic. The study that was asked for does, and the run has to agree.
type Target struct {
	Study     string         `json:"study"`
	Branch    string         `json:"branch"`
	Node      string         `json:"node"`
	Version   string         `json:"version"`
	Synthetic jobs.StudyKind `json:"synthetic,omitzero"`
}
type Draft struct {
	Schema     string    `json:"schema"`
	ID         string    `json:"id"`
	Source     Source    `json:"source"`
	Target     Target    `json:"target"`
	Text       string    `json:"text"`
	ReceivedAt time.Time `json:"received_at"`
	Status     string    `json:"status"`
	// TargetMissing marks a target that did not exist on arrival.
	TargetMissing bool `json:"target_missing,omitempty"`
	// SourceChanged marks a repeat whose content differed. The first one stays.
	SourceChanged bool `json:"source_changed,omitempty"`
	// Withheld marks a text that failed the disclosure check. It is not stored.
	Withheld bool `json:"withheld,omitempty"`
	// WithheldID tells two withheld texts of one source apart.
	WithheldID string `json:"withheld_id,omitempty"`
}

// Query records that the researcher asked for the open decisions of a study. The
// question names the id alone, and the study that it was read for says the kind.
// Ariadne shows them locally and never answers in the conversation.
type Query struct {
	Schema     string         `json:"schema"`
	ID         string         `json:"id"`
	Source     Source         `json:"source"`
	Study      string         `json:"study"`
	Synthetic  jobs.StudyKind `json:"synthetic,omitzero"`
	ReceivedAt time.Time      `json:"received_at"`
}

// ErrOtherStudy is what Known returns for a run of the study that has the same
// id and is not the one that was asked for.
var ErrOtherStudy = errors.New("想法指向同編號的另一個研究")

// Counts covers every event that the cursor has passed.
type Counts struct {
	Drafts     int `json:"drafts"`
	Queries    int `json:"queries"`
	Repeated   int `json:"repeated"`
	Malformed  int `json:"malformed"`
	OtherStudy int `json:"other_study"`
	Ignored    int `json:"ignored"`
}
type cursor struct {
	Schema string `json:"schema"`
	After  string `json:"after"`
	Counts Counts `json:"counts"`
}

// Connector reads one conversation for one study.
type Connector struct {
	Store        *jobs.Store
	Client       *yuki.Client
	Catalog      *egress.Catalog
	Conversation string
	// Access names the study, the channel and the confirmed identity.
	Access   egress.Access
	Object   policy.Object
	GrantIDs []string
	// Known reports whether a target exists in this workspace.
	Known func(Target) (bool, error)

	fault func(string)
}

func digest(v any) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(b))[:32]
}
func (s Source) id() string { return digest([]string{s.Origin, s.Entry, s.Conversation, s.Event}) }

const name = `([a-z0-9][a-z0-9-]{0,47})`

var command = regexp.MustCompile(`^#ariadne(?:\s|$)`)
var idea = regexp.MustCompile(`^#ariadne idea ` + name + `/` + name + `/([A-Za-z0-9][A-Za-z0-9._:-]{0,199})@([A-Za-z0-9][A-Za-z0-9._-]{0,199})\s+(\S(?s:.*))$`)
var pending = regexp.MustCompile(`^#ariadne pending ` + name + `\s*$`)

func (c *Connector) study() (refs.Study, error) {
	return c.Object.Owner("想法的通道 " + c.Access.Channel)
}

// permitted runs under dispatch.lock, before each page and before its result
// is stored. Reading needs the same grant as a delegation.
func (c *Connector) permitted() error {
	study, e := c.study()
	if e != nil {
		return e
	}
	p, e := policy.Current(c.Store, study)
	if e != nil {
		return e
	}
	j := &jobs.Job{Binding: jobs.Binding{Kind: "yuki", Executor: c.Access.Recipient, GrantIDs: c.GrantIDs, PolicyVersion: c.Access.PolicyVersion}}
	r, e := p.Authorize(j, c.Object, policy.Action(j, false))
	if e != nil || r.Study != c.Access.Study || r.Synthetic != c.Access.Synthetic || r.Channel != c.Access.Channel {
		return policy.ErrDenied
	}
	return nil
}
func (c *Connector) point(at string) {
	if c.fault != nil {
		c.fault(at)
	}
}

func (c *Connector) load(file string, x any) error {
	b, e := c.Store.Root.ReadFile(file)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if json.Unmarshal(b, x) != nil {
		return fmt.Errorf("%s: %w", file, jobs.ErrUnverified)
	}
	return nil
}

// Pull reads the conversation from the stored cursor to its current end.
func (c *Connector) Pull(ctx context.Context) (Counts, error) {
	study, e := c.study()
	if e != nil {
		return Counts{}, e
	}
	base := Source{Origin: c.Client.Origin(), Entry: c.Client.Entry(), Conversation: c.Conversation}
	file := "ideas/cursors/" + digest([]string{base.Origin, base.Entry, base.Conversation, study.Dir()}) + ".json"
	at := cursor{Schema: "ariadne.idea-cursor/v1"}
	if c.Known == nil || c.Catalog == nil {
		return at.Counts, jobs.ErrConflict
	}
	if e := c.Store.Locked(func() error {
		if e := c.permitted(); e != nil {
			return e
		}
		return c.load(file, &at)
	}); e != nil {
		return at.Counts, e
	}
	passed := map[string]bool{at.After: true}
	for {
		if e := c.Store.Locked(c.permitted); e != nil {
			return at.Counts, e
		}
		// The entry may have been bound to someone else since the last page.
		x, e := c.Client.Connect(ctx)
		if e != nil {
			return at.Counts, e
		}
		if x.Executor.Fingerprint() != c.Access.Recipient {
			return at.Counts, fmt.Errorf("%w: Yuki 執行身份已改變", policy.ErrDenied)
		}
		var page func() ([]yuki.Event, error)
		if e = c.Store.Locked(func() error {
			if e := c.permitted(); e != nil {
				return e
			}
			page = egress.Start(ctx, func(ctx context.Context) ([]yuki.Event, error) {
				return c.Client.Events(ctx, c.Conversation, at.After)
			})
			return nil
		}); e != nil {
			return at.Counts, e
		}
		events, e := page()
		if e != nil || len(events) == 0 {
			return at.Counts, e
		}
		c.point("read")
		next := at
		next.After = events[len(events)-1].ID
		if passed[next.After] {
			return at.Counts, fmt.Errorf("%w: 事件頁沒有前進", jobs.ErrUnverified)
		}
		passed[next.After] = true
		if e = c.store(events, base, x.Me, file, at, &next); e != nil {
			return at.Counts, e
		}
		at = next
		if len(events) < yuki.PageSize {
			return at.Counts, nil
		}
	}
}

// store writes the drafts of a page and only then moves the cursor. An
// interruption in between makes the next pull read the page again.
func (c *Connector) store(events []yuki.Event, base Source, me yuki.Me, file string, old cursor, next *cursor) error {
	// The disclosure check takes dispatch.lock itself.
	hidden := make([]bool, len(events))
	for i, ev := range events {
		if idea.MatchString(ev.Text) && mine(ev, me) {
			e := c.Catalog.Check(c.Store, c.Access, []byte(ev.Text))
			if e != nil && !errors.Is(e, egress.ErrRestricted) {
				return e
			}
			hidden[i] = e != nil
		}
	}
	return c.Store.Locked(func() error {
		if e := c.permitted(); e != nil {
			return e
		}
		var now cursor
		if e := c.load(file, &now); e != nil {
			return e
		}
		if now.After != old.After {
			return fmt.Errorf("%w: 另一個讀取已推進游標", jobs.ErrConflict)
		}
		for i, ev := range events {
			if e := c.keep(ev, base, me, hidden[i], &next.Counts); e != nil {
				return e
			}
		}
		c.point("stored")
		return c.Store.SaveLocked(file, next)
	})
}

// mine accepts the researcher under the original or the merged identity.
func mine(ev yuki.Event, me yuki.Me) bool {
	return ev.Direction == "inbound" && ev.PersonID != "" && (ev.PersonID == me.PersonID || ev.PersonID == me.RequestPersonID)
}

func (c *Connector) keep(ev yuki.Event, source Source, me yuki.Me, hidden bool, n *Counts) error {
	if !mine(ev, me) {
		n.Ignored++
		return nil
	}
	source.Event = ev.ID
	var draft Draft
	var asked string
	if m := idea.FindStringSubmatch(ev.Text); m != nil {
		draft = Draft{Target: Target{m[1], m[2], m[3], m[4], c.Object.Synthetic}, Text: m[5], Withheld: hidden}
		if hidden {
			draft.Text, draft.WithheldID = "", digest([]string{source.id(), m[5]})
		}
	} else if m := pending.FindStringSubmatch(ev.Text); m != nil {
		asked = m[1]
	}
	// The first content of an event stays, whatever a repeat says.
	file, query := "ideas/idea-"+source.id()+".json", "ideas/queries/query-"+source.id()+".json"
	var first Draft
	var old Query
	if e := errors.Join(c.load(file, &first), c.load(query, &old)); e != nil {
		return e
	}
	if first.ID != "" || old.ID != "" {
		n.Repeated++
		if first.ID == "" || first.SourceChanged {
			return nil
		}
		was := first.Target
		if was.Synthetic == jobs.Unsaid { // it may be of the other study
			was.Synthetic = c.Object.Synthetic
			if known, e := c.Known(was); e != nil && !errors.Is(e, ErrOtherStudy) {
				return e
			} else if !known {
				return nil
			}
		}
		if was.Study != c.Object.Study || was.Synthetic != c.Object.Synthetic {
			return nil // what another study keeps is not changed for this one
		}
		if was == draft.Target && first.Text == draft.Text && first.Withheld == draft.Withheld && first.WithheldID == draft.WithheldID {
			return nil
		}
		first.SourceChanged = true
		return c.Store.SaveLocked(file, first)
	}
	now := time.Now().UTC()
	switch study := draft.Target.Study + asked; {
	case study == "" && command.MatchString(ev.Text):
		n.Malformed++
		return nil
	case study == "":
		n.Ignored++
		return nil
	case study != c.Object.Study:
		n.OtherStudy++
		return nil
	case asked != "":
		n.Queries++
		return c.Store.CreateLocked(query, Query{"ariadne.idea-query/v1", "query-" + source.id(), source, asked, c.Object.Synthetic, now})
	}
	known, e := c.Known(draft.Target)
	if errors.Is(e, ErrOtherStudy) {
		n.OtherStudy++
		return nil
	}
	if e != nil {
		return e
	}
	draft.Schema, draft.ID, draft.Source, draft.ReceivedAt, draft.Status = "ariadne.idea/v1", "idea-"+source.id(), source, now, "draft"
	draft.TargetMissing = !known
	n.Drafts++
	return c.Store.CreateLocked(file, draft)
}

func list[T any](s *jobs.Store, dir, prefix string) ([]T, error) {
	files, e := fs.ReadDir(s.Root.FS(), dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var out []T
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), prefix) || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		b, e := s.Root.ReadFile(dir + "/" + f.Name())
		if e != nil {
			return nil, e
		}
		var x T
		if json.Unmarshal(b, &x) != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), jobs.ErrUnverified)
		}
		out = append(out, x)
	}
	return out, nil
}

// Drafts and Queries read what earlier pulls stored.
func Drafts(s *jobs.Store) ([]Draft, error)  { return list[Draft](s, "ideas", "idea-") }
func Queries(s *jobs.Store) ([]Query, error) { return list[Query](s, "ideas/queries", "query-") }
