package serve

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func openBench(t *testing.T, runs, work string) *Bench {
	t.Helper()
	d, e := branch.Open(runs, work)
	must(t, e)
	t.Cleanup(d.Close)
	b, e := OpenBench(d, runs, work)
	must(t, e)
	t.Cleanup(b.Close)
	return b
}

func sentence(request, text string) library.StartRequest {
	return library.StartRequest{RequestID: request, Kind: "question", Original: text}
}

func TestBench(t *testing.T) {
	runs, id := fixture(t)
	work := t.TempDir()
	b := openBench(t, runs, work)
	ran, other := refs.Study{ID: "v86", Synthetic: true}, refs.Study{ID: "new", Synthetic: true}
	for i, s := range []refs.Study{ran, other, {ID: "v86"}} {
		_, e := b.Library.SaveStart(s, refs.Researcher(), sentence("start-"+string(rune('a'+i)), "合成问题"))
		must(t, e)
	}
	all, left, e := openBench(t, runs, work).Library.Starts()
	must(t, e)
	if len(all) != 3 || len(left) != 0 {
		t.Fatal(all, left)
	}
	for _, x := range all {
		if x.HasRuns != (x.Study == ran) {
			t.Errorf("%+v", x)
		}
	}
	// Every store reads the same verified run.
	raw, e := os.ReadFile(filepath.Join(runs, id, "run.json"))
	must(t, e)
	run := refs.Ref{Study: ran, Kind: "run", ID: id, SHA256: fmt.Sprintf("%x", sha256.Sum256(raw))}
	_, e = b.Journal.External.Resolve(run)
	must(t, e)
	run.Study = other
	if _, e = b.Journal.External.Resolve(run); e == nil {
		t.Fatal("a run of another study")
	}
	// Kinds of later work are not known yet.
	if _, e = b.Journal.External.Resolve(refs.Ref{Study: ran, Kind: "hypothesis", ID: "h", SHA256: run.SHA256}); e == nil {
		t.Fatal("an unregistered kind")
	}
}

// A core finishes an interrupted write before it says where it listens.
func TestCoreFinishesInterruptedWrites(t *testing.T) {
	runs, work := t.TempDir(), t.TempDir()
	b := openBench(t, runs, work)
	b.Journal.Fault = func(at string) {
		if at == "committed" {
			panic(at)
		}
	}
	study := refs.Study{ID: "new", Synthetic: true}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the write was not interrupted")
			}
		}()
		b.Library.SaveStart(study, refs.Researcher(), sentence("start-a", "合成问题"))
	}()
	file := filepath.Join(work, "starts", study.Dir(), "v1.json")
	if _, e := os.Lstat(file); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	in, stop := io.Pipe()
	out, said := io.Pipe()
	ended := make(chan error, 1)
	go func() { ended <- Run(t.Context(), runs, work, "127.0.0.1:0", in, said) }()
	must(t, json.NewDecoder(out).Decode(new(map[string]string)))
	_, e := os.Lstat(file)
	stop.Close()
	must(t, <-ended)
	must(t, e)
}
