package notes

import (
	"encoding/json"
	"errors"
	"os"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// PrepareLocked returns the file and the content of the next version without
// storing them. A decision writes them together with what else it decides. The
// caller holds dispatch.lock.
func PrepareLocked(r *os.Root, w Write) (string, []byte, error) {
	if !fs.ID(w.RequestID) || !fs.ID(w.DecisionRequestID) || !utf8.ValidString(w.Text) {
		return "", nil, ErrInvalid
	}
	vs, e := HistoryLocked(r, w.Key)
	if e != nil {
		return "", nil, e
	}
	if w.BaseVersion != len(vs) {
		var latest *Version
		if len(vs) > 0 {
			latest = &vs[len(vs)-1]
		}
		return "", nil, &Conflict{latest}
	}
	for _, v := range vs {
		if v.RequestID == w.RequestID {
			return "", nil, &Conflict{&vs[len(vs)-1]}
		}
	}
	content := noteContent{w.Key, w.Note, w.BaseVersion + 1}
	data, e := json.Marshal(storedVersion{content, fs.Digest(content)})
	return File(w.Key, content.Version), data, e
}

// File is where one version of a note lies in the workspace.
func File(k Key, version int) string {
	return record.NoteFile(record.Study(k.Study), k.Branch, k.Node, version)
}

// HistoryLocked returns all versions of a note, oldest first. A note that nobody
// wrote yet has none.
func HistoryLocked(r *os.Root, k Key) ([]Version, error) {
	vs, _, e := history(r, k, false)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	out := make([]Version, len(vs))
	for i, v := range vs {
		out[i] = *v.result()
	}
	return out, nil
}

// LatestLocked returns the latest version of every note on a branch.
func LatestLocked(r *os.Root, study refs.Study, branch string) (map[string]int, error) {
	out := map[string]int{}
	if _, e := fs.Studies(r, "notes"); e != nil {
		return nil, e
	}
	dir, e := fs.Dir(r, false, "notes", study.Dir(), branch)
	if errors.Is(e, os.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	nodes, e := fs.Names(r, dir)
	if e != nil {
		return nil, e
	}
	for _, node := range nodes {
		vs, e := HistoryLocked(r, Key{study, branch, node})
		if e != nil {
			return nil, e
		}
		if len(vs) > 0 {
			out[node] = len(vs)
		}
	}
	return out, nil
}
