package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// F6 保護案例。子程序只收欄位名與深度，不讓測試信封影響 JSON 深度。
func deepWrite(field string, depth int, attached bool) Write {
	w := formVersion("deep", "form", 1)
	raw := json.RawMessage(strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth))
	if field == "target" {
		w.Editor.Target = raw
	} else {
		w.Editor.Fields["changes"] = raw
	}
	if !attached {
		w.Event = nil
	}
	return w
}

func TestDepthBoundary(t *testing.T) {
	for _, c := range []struct {
		field, mode string
		limit       int
	}{
		{"target", "attached", 9996}, {"target", "standalone", 9998}, {"fields", "attached", 9995}, {"fields", "standalone", 9997},
	} {
		t.Run(c.field+"/"+c.mode, func(t *testing.T) {
			t.Parallel()
			attached := c.mode == "attached"
			s := fresh(t)
			w := deepWrite(c.field, c.limit, attached)
			if attached {
				workers(t, s, operation{DeepField: c.field, Depth: c.limit, Kill: "published"})
			} else {
				put(t, s, w)
			}
			reopened := &Store{Study: s.Study, Workspace: s.Workspace}
			v, err := reopened.ReadBreakpoint(w.BPID, 1)
			must(t, err)
			if !bytes.Equal(v.Editor.Target, w.Editor.Target) || !bytes.Equal(v.Editor.Fields["changes"], w.Editor.Fields["changes"]) {
				t.Fatal("deep value changed")
			}
			log, err := reopened.Events()
			must(t, err)
			if attached && (len(log) != 1 || log[0].RequestID != w.RequestID) || !attached && len(log) != 0 {
				t.Fatal("deep replay")
			}
			bad := fresh(t)
			_, _, err = bad.WriteBreakpoint(deepWrite(c.field, c.limit+1, attached))
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("depth %d accepted: %v", c.limit+1, err)
			}
			for name, b := range disk(t, bad) {
				if b != nil && filepath.Base(name) != "session.lock" && !(filepath.Base(name) == "activity.jsonl" && len(b) == 0) {
					t.Errorf("unexpected persistent file %s", filepath.Base(name))
				}
			}
		})
	}
}
