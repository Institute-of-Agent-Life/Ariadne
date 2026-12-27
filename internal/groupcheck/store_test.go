package groupcheck

import (
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/trust/testdata/app"
)

// Two versions are saved, and then one thing happens to the files. An intact version
// can always be read by its number. The newest one can be read, and followed by
// another, only if it is certain which one that is.
func TestDamagedVersions(t *testing.T) {
	t.Parallel()
	entry := func(request string) string {
		return "intents/" + study.Dir() + "/i-" + fs.Hash([]byte(request))[:40] + ".json"
	}
	change := func(text []byte) []byte { return append(text, ' ') }
	good, lost, never := error(nil), refs.ErrDamaged, refs.ErrNotFound
	for name, x := range map[string]struct {
		change map[string]func([]byte) []byte // nil removes the file
		newest error                          // read and saved upon
		byNo   [3]error
	}{
		"intact":           {nil, good, [3]error{good, good, never}},
		"newest lost":      {edits{"v2.json": nil}, lost, [3]error{good, lost, never}},
		"older lost":       {edits{"v1.json": nil}, lost, [3]error{lost, good, never}},
		"both lost":        {edits{"v1.json": nil, "v2.json": nil}, lost, [3]error{lost, lost, never}},
		"newest changed":   {edits{"v2.json": change}, lost, [3]error{good, lost, never}},
		"older changed":    {edits{"v1.json": change}, good, [3]error{lost, good, never}},
		"one from nowhere": {edits{"v3.json": change}, lost, [3]error{good, good, lost}},
		// With an entry of the journal gone, nobody knows what else it stored.
		"entry damaged":           {edits{entry("two"): change}, good, [3]error{good, good, never}},
		"entry cut":               {edits{entry("one"): func(b []byte) []byte { return b[:9] }}, lost, [3]error{lost, good, lost}},
		"entry cut and file lost": {edits{entry("two"): func(b []byte) []byte { return b[:9] }, "v2.json": nil}, lost, [3]error{good, lost, lost}},
		// A workspace can come without its journal. Then there is nothing to compare with,
		// and a journal that begins now would call all of it damaged.
		"no journal": {edits{entry("one"): nil, entry("two"): nil}, good, [3]error{good, good, never}},
	} {
		for _, kind := range []string{groupKind, gridKind} {
			t.Run(name+" "+kind, func(t *testing.T) {
				t.Parallel()
				l := setup(t, "main")
				id, folder := "g", "groups/"+study.Dir()+"/g/"
				save := func(request string, base int) error {
					d := l.draft()
					d.BaseVersion = base
					_, _, e := l.SaveGroup(study, me, request, d)
					return e
				}
				newest := func() error { _, _, e := l.Group(study, id, 0); return e }
				if kind == gridKind {
					id, folder = refs.Sole, "specs/"+study.Dir()+"/grid/"
					specs := grid(t)
					save = func(request string, base int) error {
						_, _, e := l.SaveGrid(study, me, request, GridDraft{base, specs})
						return e
					}
					newest = func() error { _, e := l.Specs(study); return e }
				}
				app.Must(t, save("one", 0))
				app.Must(t, save("two", 1))
				for file, change := range x.change {
					if !strings.Contains(file, "/") {
						file = folder + file
					}
					if change == nil {
						app.Must(t, l.Journal.Root.Remove(file))
						continue
					}
					b, e := l.Journal.Root.ReadFile(file)
					if errors.Is(e, os.ErrNotExist) {
						b, e = l.Journal.Root.ReadFile(folder + "v2.json")
					}
					app.Must(t, e)
					app.Must(t, l.Journal.Root.WriteFile(file, change(b), 0600))
				}
				is := func(got, want error) bool { return want == nil && got == nil || want != nil && errors.Is(got, want) }
				read := func() {
					if e := newest(); !is(e, x.newest) {
						t.Error("the newest", e)
					}
					for i, want := range x.byNo {
						e := l.Journal.Read(study, []refs.Lock{refs.Reasoning, refs.Models}, func(v *refs.View) error {
							_, e := stored(v, kind, id, i+1)
							return e
						})
						if kind == groupKind {
							_, _, e = l.Group(study, id, i+1)
						}
						if !is(e, want) {
							t.Error("version", i+1, e)
						}
					}
				}
				read()
				next := x.newest // what saving comes to
				if name == "no journal" {
					next = lost
					var e error
					if kind == groupKind {
						_, _, e = l.SaveGrid(study, me, "other", GridDraft{0, grid(t)})
					} else {
						_, _, e = l.SaveGroup(study, me, "other", l.draft())
					}
					if !is(e, lost) || !strings.Contains(e.Error(), "没有日志") {
						t.Error("the other kind began a journal", e)
					}
				}
				before := app.Tree(t, path.Join(l.Workspace, folder))
				for _, base := range []int{0, 1, 2} {
					request := fmt.Sprint("next", base)
					e := save(request, base)
					var stale *refs.Stale
					switch {
					case next != nil && !is(e, next), next == nil && base < 2 && !errors.As(e, &stale), next == nil && base == 2 && e != nil:
						t.Error("saved upon", base, e)
					}
					if _, done := l.Journal.Status(study, request); (done == nil) != (e == nil) {
						t.Error("the journal says something else", base, done, e)
					}
				}
				if after := app.Tree(t, path.Join(l.Workspace, folder)); next != nil && fmt.Sprint(after) != fmt.Sprint(before) {
					t.Error("a refused save left a version", sorted(before), sorted(after))
				}
				if next != nil {
					read()
				}
			})
		}
	}
}
