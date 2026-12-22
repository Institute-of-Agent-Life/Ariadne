package simulate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/design"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	vfs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const (
	maxScript = 16 << 20 // one file of an analysis
	maxOutput = 64 << 20 // all that one replicate writes
)

// work is one execution of a plan. A later one goes on where it ended.
type work struct {
	*setup
	store   *Store
	job     string
	scripts map[string][]byte
	logs    map[string]map[int]Rep
	ends    map[string]int64
	price   int64
	cost    int64
	spent   time.Duration
}

// Run carries out the plan of a job and publishes its result. When ctx ends it
// returns without one, and the next call for the plan adds only what is missing.
func (s *Store) Run(ctx context.Context, job string, plan refs.Ref) (refs.Object, error) {
	if s.Jobs == nil {
		return refs.Object{}, design.ErrNotWired
	}
	x, err := s.load(plan)
	if err != nil {
		return refs.Object{}, err
	}
	dir := path.Join(home(plan.Study, plan.ID), "results")
	if err = s.folder(dir); err != nil {
		return refs.Object{}, err
	}
	l, err := vfs.Lock(s.root(), path.Join(home(plan.Study, plan.ID), ".run.lock"))
	if err != nil {
		return refs.Object{}, err
	}
	defer l.Close()
	if o, err := s.finished(plan); !errors.Is(err, os.ErrNotExist) {
		return o, err
	}
	// Results list those of former versions, so none may appear after a later one.
	if err = s.current(plan); err != nil {
		return refs.Object{}, err
	}
	w := &work{setup: x, store: s, job: job, logs: map[string]map[int]Rep{}, ends: map[string]int64{}}
	if w.scripts, err = s.scripts(x); err != nil {
		return refs.Object{}, err
	}
	for _, st := range x.streams {
		reps, end, err := s.reps(x, st.key)
		if err != nil {
			return refs.Object{}, err
		}
		w.logs[st.key], w.ends[st.key] = reps, end
		for _, r := range reps {
			w.cost += r.CostMicros
			w.spent += time.Duration(r.MS) * time.Millisecond
		}
	}
	halt := ""
	for _, st := range x.streams {
		if halt, err = w.fill(ctx, st); err != nil {
			return refs.Object{}, err
		}
		if halt != "" {
			break
		}
	}
	r, err := s.conclude(x, w.logs, halt, func(stream) int { return most })
	if err != nil {
		return refs.Object{}, err
	}
	if err = s.publish(resultFile(plan.Study, plan.ID, plan.Version), r); err != nil {
		return refs.Object{}, err
	}
	return s.finished(plan)
}

// fill runs the replicates that a stream still lacks. It returns the cap that
// ends the plan, if one is reached.
func (w *work) fill(ctx context.Context, st stream) (string, error) {
	t := w.tally(st)
	log, err := w.store.open(w.log(st.key), w.ends[st.key])
	if err != nil {
		return "", err
	}
	defer log.Close()
	for t.stop() == "" {
		if w.price, err = w.store.Jobs.Authorize(w.job, w.task()); err != nil {
			return "", err
		}
		if w.price < 0 {
			return "", invalid("price_micros")
		}
		for range batch {
			r, ok := w.logs[st.key][t.reps+1]
			if !ok {
				halt := ""
				if r, halt, err = w.next(ctx, log, st, t.reps+1); err != nil || halt != "" {
					return halt, err
				}
			}
			t.add(r)
		}
	}
	return "", nil
}

// next runs one replicate within what is left of the caps and stores it.
func (w *work) next(ctx context.Context, log *writer, st stream, rep int) (Rep, string, error) {
	left := time.Duration(w.plan.Caps.Minutes)*time.Minute - w.spent
	if w.price > w.plan.Caps.CostMicros-w.cost {
		return Rep{}, stopCost, nil
	}
	if left <= 0 {
		return Rep{}, stopMinutes, nil
	}
	if err := ctx.Err(); err != nil {
		return Rep{}, "", err
	}
	limited, cancel := context.WithTimeout(ctx, left)
	defer cancel()
	start := time.Now()
	run := w.store.run
	if run == nil {
		run = func(_ *setup, st stream, rep int) (Rep, error) { return w.replicate(limited, st, rep) }
	}
	r, err := run(w.setup, st, rep)
	// What was cut off says nothing about the script. It is run again later.
	if limited.Err() != nil && !errors.Is(err, ErrRunning) {
		if ctx.Err() != nil {
			return r, "", ctx.Err()
		}
		return r, stopMinutes, nil
	}
	if err != nil {
		return r, "", err
	}
	r.Binding, r.Stream, r.Rep, r.CostMicros, r.MS = w.binding, st.key, rep, w.price, time.Since(start).Milliseconds()
	if err = log.append(r); err != nil {
		return r, "", err
	}
	w.logs[st.key][rep] = r
	w.cost += r.CostMicros
	w.spent += time.Duration(r.MS) * time.Millisecond
	return r, "", nil
}

// scripts reads the files of the analysis once and holds them to its digests.
func (s *Store) scripts(x *setup) (map[string][]byte, error) {
	if s.Files == nil {
		return nil, design.ErrNotWired
	}
	root, err := s.Files(x.ref.Study)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := map[string][]byte{}
	for _, f := range x.manifest.Files {
		if f.Role == "input" {
			continue
		}
		b, err := script(root, f.Path)
		if err != nil {
			return nil, err
		}
		if vfs.Hash(b) != f.SHA256 {
			return nil, fmt.Errorf("%w：%s", refs.ErrDigest, f.Path)
		}
		out[f.Path] = b
	}
	decl, given := out[declaration]
	if !given {
		out[declaration] = x.analysis.Decl
		return out, nil
	}
	a, err := refs.Canonical(json.RawMessage(decl))
	b, e := refs.Canonical(x.analysis.Decl)
	if err != nil || e != nil || string(a) != string(b) {
		return nil, invalid("analysis.decl")
	}
	return out, nil
}

func script(root *os.Root, name string) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !i.Mode().IsRegular() || i.Size() > maxScript {
		return nil, invalid("analysis.files." + name)
	}
	return io.ReadAll(f)
}

// declaration is where the reader of model reports looks for the declaration.
const declaration = "model.json"

// marked completes the manifest of the analysis for one replicate. It differs
// from the one of a real run in the mark and in having no reference.
func (x *setup) marked(st stream, rep int, inputs map[string][]byte, scripts map[string][]byte) ([]byte, error) {
	list := []design.Input{}
	for _, name := range files {
		list = append(list, design.Input{Path: name, SHA256: vfs.Hash(inputs[name])})
	}
	b, err := design.Manifest(x.analysis, list)
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	var sources []json.RawMessage
	if json.Unmarshal(b, &m) != nil || json.Unmarshal(m["files"], &sources) != nil {
		return nil, refs.ErrDamaged
	}
	put := func(name string, v any) {
		if err == nil {
			m[name], err = json.Marshal(v)
		}
	}
	if !x.declares() {
		f, e := json.Marshal(baseline.Source{Path: declaration, Role: "support", SHA256: vfs.Hash(scripts[declaration])})
		sources, err = append(sources, f), e
		put("files", sources)
	}
	put("reference", map[string]string{"kind": "none"})
	put("simulated", x.mark(st, rep))
	if err != nil {
		return nil, err
	}
	return refs.Canonical(m)
}

func (x *setup) declares() bool {
	for _, f := range x.manifest.Files {
		if f.Path == declaration {
			return true
		}
	}
	return false
}

func (x *setup) mark(st stream, rep int) baseline.Simulation {
	r := x.ref
	return baseline.Simulation{Plan: baseline.Plan{Study: baseline.PlanStudy{ID: r.Study.ID, Synthetic: r.Study.Synthetic}, Kind: r.Kind, ID: r.ID, Version: r.Version, SHA256: r.SHA256},
		Scenario: st.key, Rep: rep}
}

// replicate runs the command of the analysis on data of its own, in the same
// layout as a real run. The folder goes once its outcome is known: the plan can
// make it again.
func (w *work) replicate(ctx context.Context, st stream, rep int) (out Rep, err error) {
	root := w.store.root()
	dir := path.Join("work", vfs.Hash([]byte(fmt.Sprintf("%s\x00%s\x00%d", w.binding, st.key, rep)))[:24])
	if err = root.RemoveAll(dir); err != nil {
		return out, err
	}
	inputs := st.world.generate(*w.plan.Seed, st.key, rep)
	manifest, err := w.marked(st, rep, inputs, w.scripts)
	if err != nil {
		return out, err
	}
	control, end, err := w.store.Jobs.Open(w.job)
	if err != nil {
		return out, err
	}
	if control == nil || control.PGID <= 1 { // without a group of its own nobody could tell what is left
		return out, errors.Join(ErrRunning, end())
	}
	finish := sync.OnceValue(func() error {
		if err := end(); err != nil {
			return errors.Join(ErrRunning, err)
		}
		if err := syscall.Kill(-control.PGID, 0); !errors.Is(err, syscall.ESRCH) {
			return ErrRunning
		}
		return nil
	})
	defer func() {
		// The folder goes in any case, unless something may still write to it.
		if e := finish(); e != nil {
			err = errors.Join(err, e)
		} else {
			err = errors.Join(err, root.RemoveAll(dir))
		}
	}()
	for _, part := range []map[string][]byte{inputs, w.scripts, {"manifest.json": manifest}} {
		for name, data := range part {
			if err = put(root, path.Join(dir, "study", name), data); err != nil {
				return out, err
			}
		}
	}
	base := filepath.Join(root.Name(), filepath.FromSlash(dir))
	stop := context.AfterFunc(ctx, control.Stop)
	defer stop()
	out.Manifest = vfs.Hash(manifest)
	line, _, err := baseline.RunSimulated(filepath.Join(base, "study", "manifest.json"), filepath.Join(base, "runs"), func(m *baseline.Simulation, sha string) error {
		if *m != w.mark(st, rep) || sha != out.Manifest {
			return refs.ErrDigest
		}
		return ctx.Err()
	}, control)
	if err != nil {
		return out, err
	}
	// Nothing may write any more when the outcome is read.
	if err = finish(); err != nil || ctx.Err() != nil {
		return out, errors.Join(err, ctx.Err())
	}
	return out, w.read(filepath.Join(base, "runs", strings.Fields(line)[1]), &out)
}

func put(root *os.Root, name string, data []byte) error {
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	return root.WriteFile(name, data, 0o600)
}

// oversized adds up what a replicate wrote before any of it is read.
func oversized(dir string) (bool, error) {
	total := int64(0)
	err := filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		i, err := e.Info()
		if err == nil {
			total += i.Size()
		}
		return err
	})
	return total > maxOutput, err
}
