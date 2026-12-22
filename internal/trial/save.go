package trial

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

var schemas = map[Kind]string{Sequence: specdiff.SequenceSchema, Audit: "ariadne.audit-result/v1", "lists": specdiff.ListsSchema, "inference": specdiff.InferenceSchema, "engines": specdiff.EnginesSchema}

func SaveTable(workspace, requestID string, kind Kind, request any, raw []byte, clock func() time.Time) (*Saved, error) {
	return (Store{Workspace: workspace, Clock: clock}).save(requestID, kind, request, raw)
}

func sameJSON(a, b []byte) bool {
	var x, y any
	left, e := contrast.DecodeUnique(a, &x)
	if e != nil {
		return false
	}
	right, e := contrast.DecodeUnique(b, &y)
	return e == nil && len(contrast.JSONDifferences(left, right)) == 0
}

func validTable(kind Kind, request, raw []byte) bool {
	var h struct {
		Schema, Run string
		Request     json.RawMessage
	}
	if _, e := contrast.DecodeUnique(raw, &h); e != nil || h.Schema == "" || schemas[kind] != h.Schema {
		return false
	}
	if kind == Audit {
		var q struct{ Run string }
		return json.Unmarshal(request, &q) == nil && q.Run != "" && q.Run == h.Run
	}
	return sameJSON(h.Request, request)
}

func (s Store) save(id string, k Kind, q any, b []byte) (*Saved, error) {
	req := storage.JSON(q)
	if !storage.NewID(id) || strings.HasSuffix(id, ".saved") || strings.HasSuffix(id, ".saving") || req == nil {
		return nil, reject(Invalid, "table")
	}
	r, e := os.OpenRoot(s.Workspace)
	if e != nil {
		return nil, reject(Invalid, "workspace")
	}
	defer r.Close()
	prefix := "comparisons/" + id
	l, e := storage.Lock(r, prefix+".lock", syscall.LOCK_EX)
	if e != nil {
		return nil, safe(e)
	}
	defer l.Close()
	file, intent, done := prefix+".json", prefix+".saving.json", prefix+".saved.json"
	expected := Saved{"ariadne.comparison-save/v1", id, k, file, estmodel.SHA(b), req, "", "researcher"}
	existing, err := storage.Read(r, file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, safe(err)
	}
	if err == nil && !bytes.Equal(existing, b) {
		return nil, reject(Conflict, "request_id")
	}
	hasIntent, complete := false, false
	for _, p := range []string{intent, done} {
		raw, e := storage.Read(r, p)
		if errors.Is(e, fs.ErrNotExist) {
			continue
		}
		var x Saved
		if e != nil || json.Unmarshal(raw, &x) != nil || !validTime(x.SavedAt) {
			return nil, reject(TimeUnknown, "saved_at")
		}
		if expected.SavedAt == "" {
			expected.SavedAt = x.SavedAt
		}
		if !sameJSON(raw, storage.JSON(expected)) {
			return nil, reject(Conflict, "request_id")
		}
		hasIntent = hasIntent || p == intent
		complete = complete || p == done
	}
	if !validTable(k, req, b) {
		return nil, reject(Invalid, "table")
	}
	if !hasIntent && !complete {
		if err == nil {
			return nil, reject(TimeUnknown, "saved_at")
		}
		expected.SavedAt = s.now()
		if e = storage.Atomic(r, intent, storage.JSON(expected), false, s.rename); e != nil {
			return nil, safe(e)
		}
		hasIntent = true
	}
	if err != nil {
		if complete {
			return nil, reject(EvidenceMissing, "table")
		}
		if e = storage.Atomic(r, file, b, false, s.rename); e != nil {
			return nil, safe(e)
		}
	}
	if !complete {
		if e = storage.Atomic(r, done, storage.JSON(expected), false, s.rename); e != nil {
			return nil, safe(e)
		}
	}
	if hasIntent {
		if e = r.Remove(intent); e != nil {
			return nil, safe(e)
		}
		if e = storage.Sync(r, "comparisons"); e != nil {
			return nil, safe(e)
		}
	}
	return &expected, nil
}
