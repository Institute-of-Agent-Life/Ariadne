package notes

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

func adoption(t *testing.T, r *os.Root, w Write) *record.Intent {
	t.Helper()
	file, data, e := PrepareLocked(r, w)
	if e != nil {
		t.Fatal(e)
	}
	zeros := strings.Repeat("0", 64)
	d := record.Decision{RequestID: w.DecisionRequestID, Kind: record.AdoptText, Study: record.Study{ID: "t01", Synthetic: true}, At: "2025-01-01T00:00:00Z", Entry: record.EntryDecision,
		ProposedBy: "tester", DecidedBy: "tester", Reason: "synthetic", Seen: &record.Seen{}, PreviewSHA256: &zeros,
		Text:    &record.Text{SourceNote: record.NoteKey{Branch: "side", Node: w.Node}, SourceVersion: 1, SourceEnd: 1, TargetNote: record.NoteKey{Branch: w.Branch, Node: w.Node}, TargetBaseVersion: w.BaseVersion, Op: "insert"},
		Outputs: []record.Ref{{Kind: "note", File: file, Version: w.BaseVersion + 1, SHA256: fs.Hash(data)}}}
	in := record.NewIntent(d)
	in.Add(file, data)
	index := map[string]any{"request_id": in.RequestID, "id": in.Decision.ID, "complete": false, "planned": []string{file}}
	allocated, _ := json.Marshal(index)
	index["complete"], index["result_sha256"] = true, fs.Digest(in.Decision)
	finished, _ := json.Marshal(index)
	in.Index = &record.File{Path: record.IndexFile("decision", in.RequestID), Data: finished}
	if e = errors.Join(r.MkdirAll("http-requests/decision", 0700), r.WriteFile(in.Index.Path, allocated, 0600)); e != nil {
		t.Fatal(e)
	}
	return in
}

// A version that a decision promised comes before an edit that was made after
// the interruption. The edit is refused and kept.
func TestPromisedVersion(t *testing.T) {
	dir := t.TempDir()
	r, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if _, e = Save(dir, req("one")); e != nil {
		t.Fatal(e)
	}
	w := req("take")
	w.BaseVersion, w.DecisionRequestID = 1, "take"
	cut := errors.New("cut")
	if e = record.Commit(r, adoption(t, r, w), func(string) error { return cut }); !errors.Is(e, cut) {
		t.Fatal(e)
	}
	edit := req("two")
	edit.BaseVersion = 1
	var c *Conflict
	if _, e = Save(dir, edit); !errors.As(e, &c) || c.Latest.Version != 2 || c.Latest.DecisionRequestID != "take" {
		t.Fatal(e, c)
	}
	if _, e = os.Stat(dir + "/notes/t01@synthetic/base/x/conflicts/1.json"); e != nil {
		t.Fatal("the edit was lost", e)
	}
	if v, e := Read(dir, w.Key, 0); e != nil || v.Text != w.Text || v.Version != 2 {
		t.Fatal(v, e)
	}
}

func TestPrepareRefuses(t *testing.T) {
	dir := t.TempDir()
	r, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if _, e = Save(dir, req("one")); e != nil {
		t.Fatal(e)
	}
	for name, change := range map[string]func(*Write){
		"old base":     func(w *Write) { w.BaseVersion = 0 },
		"used request": func(w *Write) { w.RequestID = "one" },
	} {
		w := req("take")
		w.BaseVersion, w.DecisionRequestID = 1, "take"
		change(&w)
		var c *Conflict
		if _, _, e := PrepareLocked(r, w); !errors.As(e, &c) || c.Latest.Version != 1 {
			t.Error(name, e)
		}
	}
	w := req("take")
	w.BaseVersion = 1
	if _, _, e := PrepareLocked(r, w); !errors.Is(e, ErrInvalid) {
		t.Error("a decision without a request", e)
	}
	latest, e := LatestLocked(r, t01, "base")
	if e != nil || len(latest) != 1 || latest["x"] != 1 {
		t.Fatal(latest, e)
	}
	if latest, e = LatestLocked(r, t01, "other"); e != nil || len(latest) != 0 {
		t.Fatal(latest, e)
	}
}
