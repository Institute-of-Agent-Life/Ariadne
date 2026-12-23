package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func TestShownResults(t *testing.T) {
	work := t.TempDir()
	of := refs.Study{ID: "study", Synthetic: true}
	s := &Store{Workspace: work, Study: of}
	// A log from before these events is read as it is, and goes on.
	old := `{"seq":1,"at":"2026-10-01T12:00:00Z","actor":"researcher","type":"open_study","study":{"id":"study","synthetic":true},"request_id":"old"}` + "\n"
	dir := filepath.Join(work, "sessions", of.Dir())
	if e := errors.Join(os.MkdirAll(dir, 0700), os.WriteFile(filepath.Join(dir, "activity.jsonl"), []byte(old), 0600)); e != nil {
		t.Fatal(e)
	}
	sha := strings.Repeat("a", 64)
	event := func(id, kind, surface string, x *Shown) Event {
		return Event{Actor: "researcher", RequestID: id, Type: kind, Surface: surface, Shown: x}
	}
	begun := event("begin", CoverageStarted, "", &Shown{Synthetic: true, Older: true})
	seen := event("seen", ResultShown, "tree", &Shown{Synthetic: true, Run: "r1", RunSHA256: sha})
	for _, e := range []Event{begun, seen, seen} {
		if _, err := s.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	for name, e := range map[string]Event{
		"no run":              event("a", ResultShown, "tree", &Shown{RunSHA256: sha}),
		"no digest":           event("a", ResultShown, "tree", &Shown{Run: "r1"}),
		"no surface":          event("a", ResultShown, "", &Shown{Run: "r1", RunSHA256: sha}),
		"another surface":     event("a", ResultShown, "note", &Shown{Run: "r1", RunSHA256: sha}),
		"nothing":             event("a", ResultShown, "tree", nil),
		"older":               event("a", ResultShown, "tree", &Shown{Run: "r1", RunSHA256: sha, Older: true}),
		"coverage of a run":   event("a", CoverageStarted, "", &Shown{Run: "r1"}),
		"coverage on surface": event("a", CoverageStarted, "tree", &Shown{}),
		"on another event":    event("a", "open_study", "", &Shown{}),
		"free text":           {Actor: "researcher", RequestID: "a", Type: CoverageStarted, Shown: &Shown{}, Title: "text"},
	} {
		if _, err := s.Append(e); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	all, err := (&Store{Workspace: work, Study: of}).Events()
	if err != nil || len(all) != 3 || all[0].Type != "open_study" || !all[1].Shown.Older || all[2].Shown.Run != "r1" || all[2].Seq != 3 {
		t.Fatal(all, err)
	}
	// They say nothing about where the researcher left off.
	state, err := s.ReadState()
	if err != nil || Resolve(state).Rule != "home" {
		t.Fatal(state, err)
	}
	now, err := os.ReadFile(filepath.Join(dir, "activity.jsonl"))
	if err != nil || !strings.HasPrefix(string(now), old) {
		t.Fatal(string(now), err)
	}
}
