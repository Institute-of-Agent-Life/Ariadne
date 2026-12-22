package serve

import (
	"os"
	"strings"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

// Bench holds the stores of literature, models and suggestions of a workspace.
// The core and every command use the same one.
type Bench struct {
	Journal     *refs.Journal
	Library     *library.Store
	Models      *causal.Store
	Suggestions *suggest.Store

	d       *branch.Dispatcher
	root    *os.Root
	runs    string
	mu      sync.Mutex
	studies map[string]refs.Study // of the runs that were verified
}

// OpenBench does not take over the dispatcher, which has to stay open as long.
func OpenBench(d *branch.Dispatcher, runs, workspace string) (*Bench, error) {
	work, err := realRoot(workspace)
	if err != nil {
		return nil, err
	}
	archive, err := realRoot(runs)
	if err != nil {
		work.Close()
		return nil, err
	}
	archive.Close()
	b := &Bench{d: d, root: work, runs: archive.Name(), studies: map[string]refs.Study{}}
	trusted := refs.Archive{Runs: b.runs, Trust: d.Trusted}
	b.Journal = &refs.Journal{Root: work, External: refs.Registry{"run": trusted, "script": trusted}, Proposer: d, Baseline: d}
	b.Library = &library.Store{Journal: b.Journal, HasRuns: b.hasRuns}
	b.Models = &causal.Store{Journal: b.Journal, Library: b.Library, Runs: causal.Archive{Archive: trusted, Request: d.Request}}
	b.Library.Impact = b.Models
	b.Suggestions = suggest.New(b.Library, causal.Models{Store: b.Models}, causal.Experiments{Store: b.Models})
	b.Suggestions.Aliases = b.Models.Aliases
	return b, nil
}

func (b *Bench) Close() { b.root.Close() }

// Recover finishes what an earlier process left.
func (b *Bench) Recover() error { return b.Journal.Recover() }

// hasRuns looks at every run on the tree. A verified archive does not change its
// study, so each is read once.
func (b *Bench) hasRuns(study refs.Study) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	dirs, err := os.ReadDir(b.runs)
	if err != nil {
		return false, err
	}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		s, known := b.studies[d.Name()]
		if !known {
			r := lineage.Open(b.runs + "/" + d.Name())
			if !r.Eligibility.OK() {
				continue
			}
			s = refs.Study{ID: r.Declaration.Study.ID, Synthetic: r.Declaration.Synthetic}
			b.studies[d.Name()] = s
		}
		if s == study {
			return true, nil
		}
	}
	return false, nil
}
