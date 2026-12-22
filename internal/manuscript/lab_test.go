package manuscript

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

const examples = "../../examples/p13-paper/"

var (
	home  = refs.Study{ID: "north", Synthetic: true}
	south = refs.Study{ID: "south", Synthetic: true}
	me    = refs.Researcher()
	bot   = refs.Assistant("job-1", "seat-1")
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func is(t testing.TB, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

// refused expects the reasons of a refusal.
func refused(t testing.TB, err error, reasons ...string) {
	t.Helper()
	var r *library.Refused
	if !errors.As(err, &r) || !slices.Equal(r.Reasons, reasons) {
		t.Fatalf("got %v, want %v", err, reasons)
	}
}
func encoded(t testing.TB, x any) string {
	t.Helper()
	b, err := json.Marshal(x)
	must(t, err)
	return string(b)
}
func equal(t testing.TB, got, want any) {
	t.Helper()
	if a, b := encoded(t, got), encoded(t, want); a != b {
		t.Fatalf("got  %s\nwant %s", a, b)
	}
}

// The scripts of the synthetic paper, and what has to come out of them.
type scripts struct {
	Paper struct {
		Plans map[string][3]json.RawMessage
	}
	Expected struct {
		Formats struct {
			Paragraphs, Sentences, Notes int
			Cross_Node                   bool
		}
		Align map[string][]struct {
			Old, New        int
			Source, Target  Span
			How             string
			Meaning_Changed bool
			Decision        string
		}
		V287 struct {
			Order                []string
			Split                int
			Detached, Shifted    bool
			Protected, Tombstone string
			Frozen               []int
			Margin_To            int
		}
	}
}

var load = sync.OnceValues(func() (s scripts, err error) {
	for name, out := range map[string]any{"paper.json": &s.Paper, "expected.json": &s.Expected} {
		b, e := os.ReadFile(examples + name)
		if err = errors.Join(err, e); e == nil {
			err = errors.Join(err, json.Unmarshal(b, out))
		}
	}
	return s, err
})

func script(t testing.TB) scripts {
	t.Helper()
	s, err := load()
	must(t, err)
	return s
}
