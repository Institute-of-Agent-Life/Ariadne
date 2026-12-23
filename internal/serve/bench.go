package serve

import (
	"os"
	"sync"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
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
	Shown       *ShownLog

	d        *branch.Dispatcher
	root     *os.Root
	runs     string
	adapters map[string]library.Searcher
	taken    []*os.Root // where the scripted databases remember their requests

	mu       sync.Mutex
	catalogs map[string]catalog
}

type catalog struct {
	records *egress.Catalog
	print   string // of the archive that they are from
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
	b := &Bench{d: d, root: work, runs: archive.Name(), Shown: OpenShownLog(archive.Name(), work.Name()), catalogs: map[string]catalog{}}
	if b.adapters, b.taken, err = scripted(work, d.Jobs()); err != nil {
		b.Close()
		return nil, err
	}
	trusted := refs.Archive{Runs: b.runs, Trust: d.Trusted}
	b.Journal = &refs.Journal{Root: work, External: refs.Registry{"run": trusted, "script": trusted}, Proposer: d, Baseline: d}
	b.Library = &library.Store{Journal: b.Journal, HasRuns: b.hasRuns}
	b.Models = &causal.Store{Journal: b.Journal, Library: b.Library, Runs: causal.Archive{Archive: trusted, Request: d.Request}, Activity: b.Shown}
	b.Library.Impact = b.Models
	b.Suggestions = suggest.New(b.Library, causal.Models{Store: b.Models}, causal.Experiments{Store: b.Models})
	b.Suggestions.Aliases = b.Models.Aliases
	return b, nil
}

func (b *Bench) Close() {
	for _, r := range b.taken {
		r.Close()
	}
	b.root.Close()
}

// Recover finishes what an earlier process left.
func (b *Bench) Recover() error { return b.Journal.Recover() }

// hasRuns counts a damaged run too. One of an unknown study is not said to be of
// this one, because it would be counted for every study.
func (b *Bench) hasRuns(study refs.Study) (bool, error) {
	runs, err := b.Shown.of(study)
	return len(runs.whole)+len(runs.damaged) > 0, err
}

// Begin saves a start. The log of what was shown begins with it, before there can
// be a result. If it cannot begin now, it begins later, and says that it did.
func (b *Bench) Begin(study refs.Study, by refs.Actor, q library.StartRequest) (refs.Object, error) {
	o, err := b.Library.SaveStart(study, by, q)
	if err == nil {
		_ = b.Shown.Cover(study)
	}
	return o, err
}

// BeginWithFiles does the same for a study that starts from files.
func (b *Bench) BeginWithFiles(study refs.Study, by refs.Actor, q library.FilesRequest) (refs.Object, error) {
	o, err := b.Library.AddFiles(study, by, q)
	if err == nil {
		_ = b.Shown.Cover(study)
	}
	return o, err
}
