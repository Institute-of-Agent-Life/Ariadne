package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Draft is one saved version of something that is not decided yet. Versions are
// never changed. A new one names the version that its author had seen.
type Draft struct {
	Schema    string `json:"schema"`
	ID        string `json:"draft_id"`
	Version   int    `json:"version"`
	Base      int    `json:"base_version"`
	RequestID string `json:"request_id"`
	TaskID    string `json:"task_id"`
	Takeover  string `json:"takeover_id,omitempty"`
	By        string `json:"by"`
	// Content has named fields. "label" is only shown and changes no result.
	Content map[string]json.RawMessage `json:"content"`
	At      string                     `json:"at"`
}

// DraftConflict keeps all three sides of two edits from one version.
type DraftConflict struct {
	Start, Theirs, Yours Draft
	// Fields that both sides changed, and to different values.
	Fields []string
}

func (c *DraftConflict) Error() string { return "草稿已有較新的版本，沒有覆蓋" }
func (c *DraftConflict) Unwrap() error { return ErrConflict }

func draftFile(id string, n int) string { return fmt.Sprintf("drafts/%s/v%d.json", id, n) }

// SaveDraft appends a version if d.Base is the latest one. Base 0 starts a
// draft. The same request returns the version that it stored.
func (s *Store) SaveDraft(d Draft) (Draft, error) {
	d.Schema, d.Version, d.At = "ariadne.draft/v1", d.Base+1, ""
	if !safe.MatchString(d.ID) || !safe.MatchString(d.RequestID) || !safe.MatchString(d.TaskID) || strings.TrimSpace(d.By) == "" || d.Base < 0 || len(d.Content) == 0 {
		return d, ErrConflict
	}
	e := s.Locked(func() error {
		if e := s.RepairDirtyLocked(); e != nil {
			return e
		}
		all, e := s.Draft(d.ID)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		for _, old := range all {
			if old.RequestID != d.RequestID {
				continue
			}
			same := d
			same.At, same.Takeover = old.At, old.Takeover
			if fs.Meaning(same) != fs.Meaning(old) {
				return ErrConflict
			}
			d = old
			return nil
		}
		if d.Base > len(all) || len(all) > 0 && all[0].TaskID != d.TaskID {
			return ErrConflict
		}
		// Whether the edit belongs to a takeover is decided with the edit.
		held, e := s.Takeovers()
		if e != nil {
			return e
		}
		d.Takeover = ""
		for _, t := range held {
			if t.TaskID == d.TaskID {
				d.Takeover = t.ID
			}
		}
		if d.Base < len(all) {
			c := &DraftConflict{Theirs: all[len(all)-1], Yours: d, Fields: []string{}}
			if d.Base > 0 {
				c.Start = all[d.Base-1]
			}
			theirs := Changed(c.Start.Content, c.Theirs.Content)
			for _, name := range Changed(c.Start.Content, d.Content) {
				if slices.Contains(theirs, name) && len(Changed(only(c.Theirs.Content, name), only(d.Content, name))) > 0 {
					c.Fields = append(c.Fields, name)
				}
			}
			return c
		}
		d.At = time.Now().UTC().Format(time.RFC3339Nano)
		return s.decide(draftSaved, d.TaskID, draftFile(d.ID, d.Version), d)
	})
	return d, e
}

// Draft returns all versions of a draft, oldest first.
func (s *Store) Draft(id string) ([]Draft, error) {
	if !safe.MatchString(id) {
		return nil, ErrConflict
	}
	var out []Draft
	for n := 1; ; n++ {
		var d Draft
		e := s.load(draftFile(id, n), &d)
		if errors.Is(e, os.ErrNotExist) {
			if n == 1 {
				return nil, e
			}
			return out, nil
		}
		if e != nil {
			return nil, e
		}
		if d.Schema != "ariadne.draft/v1" || d.ID != id || d.Version != n || d.Base != n-1 {
			return nil, ErrUnverified
		}
		out = append(out, d)
	}
}

// Drafts lists the latest version of every draft.
func (s *Store) Drafts() ([]Draft, error) {
	names, e := s.names("drafts")
	if e != nil {
		return nil, e
	}
	out := []Draft{}
	for _, id := range names {
		if strings.HasPrefix(id, ".") {
			continue
		}
		all, e := s.Draft(id)
		if errors.Is(e, os.ErrNotExist) {
			continue // interrupted before its first version
		}
		if e != nil {
			return nil, e
		}
		out = append(out, all[len(all)-1])
	}
	return out, nil
}

// only keeps one field, if it is there at all.
func only(content map[string]json.RawMessage, name string) map[string]json.RawMessage {
	if v, ok := content[name]; ok {
		return map[string]json.RawMessage{name: v}
	}
	return nil
}

// Changed names the fields that differ, in order.
func Changed(from, to map[string]json.RawMessage) []string {
	out := []string{}
	for name, v := range to {
		if old, ok := from[name]; !ok || !equal(old, v) {
			out = append(out, name)
		}
	}
	for name := range from {
		if _, ok := to[name]; !ok {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Invalidates reports whether a change makes earlier steps useless. A name that
// is only shown does not.
func Invalidates(changed []string) bool {
	return slices.ContainsFunc(changed, func(name string) bool { return name != "label" })
}

func equal(a, b json.RawMessage) bool {
	var x, y bytes.Buffer
	if json.Compact(&x, a) != nil || json.Compact(&y, b) != nil {
		return false
	}
	return bytes.Equal(x.Bytes(), y.Bytes())
}
