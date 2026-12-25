package session

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// A path is relative to fields. Reject bad escapes rather than accidentally
// selecting a literal key in a form produced by an older editor.
func focusKey(segment string) (string, bool) {
	for i := 0; i < len(segment); i++ {
		if segment[i] == '~' {
			i++
			if i == len(segment) || segment[i] != '0' && segment[i] != '1' {
				return "", false
			}
		}
	}
	return strings.ReplaceAll(strings.ReplaceAll(segment, "~1", "/"), "~0", "~"), true
}

// A focused container still carries the identity of the array item.
func scalar(value any) bool {
	switch value.(type) {
	case string, json.Number, bool, nil:
		return true
	}
	return false
}

// Resolve against a private decoded tree. When an index is involved retain
// the outermost array with just the focused leaf masked, so every other
// element and sibling field must agree before reusing an index.
func (e Editor) focusValue(f Focus) (value any, array []any, ok bool) {
	parts := strings.Split(f.Field, "/")
	if parts[0] == "" {
		return nil, nil, false
	}
	if _, literal := e.Fields[f.Field]; literal && len(parts) > 1 {
		return nil, nil, false
	}
	key, valid := focusKey(parts[0])
	if !valid || !fs.UniqueJSON(e.Fields[key]) {
		return nil, nil, false
	}
	d := json.NewDecoder(bytes.NewReader(e.Fields[key]))
	d.UseNumber()
	if d.Decode(&value) != nil {
		return nil, nil, false
	}
	for i, segment := range parts[1:] {
		last := i == len(parts)-2
		switch parent := value.(type) {
		case map[string]any:
			k, valid := focusKey(segment)
			if !valid {
				return nil, nil, false
			}
			value, ok = parent[k]
			if !ok {
				return nil, nil, false
			}
			if last && array != nil && scalar(value) {
				parent[k] = nil
			}
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(parent) || strconv.Itoa(index) != segment {
				return nil, nil, false
			}
			if array == nil {
				array = parent
			}
			value = parent[index]
			if last && scalar(value) {
				parent[index] = nil
			}
		default:
			return nil, nil, false
		}
	}
	if text, isText := value.(string); isText {
		return value, array, f.End <= utf8.RuneCountInString(text)
	}
	return value, array, f.Start == 0 && f.End == 0 && f.Direction == "none"
}

// The broader on-disk validator intentionally accepts pre-path forms.
func (e Editor) validNewFocus() bool {
	if e.Surface != "proposal" && e.Surface != "judgment" {
		return true
	}
	_, _, ok := e.focusValue(e.Focus)
	return ok
}

func restoredFocus(original, snapshot, latest Editor) string {
	if !fs.UniqueJSON(original.Target) || !fs.UniqueJSON(snapshot.Target) || !fs.UniqueJSON(latest.Target) {
		return "out_of_range"
	}
	target := fs.Meaning(original.Target)
	if fs.Meaning(snapshot.Target) != target || fs.Meaning(latest.Target) != target {
		return "target_changed"
	}
	old, a, ok := snapshot.focusValue(snapshot.Focus)
	if !ok {
		return "out_of_range"
	}
	current, b, ok := latest.focusValue(snapshot.Focus)
	_, wasText := old.(string)
	_, isText := current.(string)
	if !ok || wasText != isText || !reflect.DeepEqual(a, b) {
		return "out_of_range"
	}
	return "ok"
}
