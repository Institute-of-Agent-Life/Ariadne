package simulate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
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
	maxScript  = 16 << 20 // one file of an analysis
	maxScripts = 64 << 20 // all of them
	maxOutput  = 64 << 20 // all that the commands of one replicate write
)

// work is one execution of a plan. A later one goes on where it ended.
type work struct {
	*setup
	store   *Store
	job     string
	scripts map[string][]byte
	history
	ledger *writer
	price  int64
}

// folder is where the commands run. It lies within what the lock of the plan
// covers, so no other plan can use or clear it.
func (w *work) folder() string { return path.Join(home(w.ref.Study, w.ref.ID), "work") }

// empty removes the folder, but nothing that a link on the way to it leads to.
func (w *work) empty() error {
	if err := w.store.folder(home(w.ref.Study, w.ref.ID), false); err != nil {
		return err
	}
	return w.store.root().RemoveAll(w.folder())
}

// Run carries out the plan of a job and publishes its result. When ctx ends it
// returns without one, and the next call for the plan adds only what is missing.
func (s *Store) Run(ctx context.Context, job string, plan refs.Ref) (refs.Object, error) {
	if s.Jobs == nil {
		return refs.Object{}, design.ErrNotWired
	}
	if !vfs.ID(job) {
		return refs.Object{}, invalid("job")
	}
	x, err := s.load(plan)
	if err != nil {
		return refs.Object{}, err
	}
	if err = s.folder(path.Join(home(plan.Study, plan.ID), "results"), true); err != nil {
		return refs.Object{}, err
	}
	l, err := vfs.Lock(s.root(), path.Join(home(plan.Study, plan.ID), ".run.lock"))
	if err != nil {
		return refs.Object{}, err
	}
	defer l.Close()
	o, err := s.finished(plan)
	if err == nil {
		if _, err = s.Result(o.Ref); err != nil {
			return refs.Object{}, err
		}
		return o, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return refs.Object{}, err
	}
	w := &work{setup: x, store: s, job: job}
	if err = w.authorize(); err != nil {
		return refs.Object{}, err
	}
	// All that is there is read and checked before any of it is touched.
	if w.history, err = s.history(x); err != nil {
		return refs.Object{}, err
	}
	used := w.account.of(x.binding)
	stops := used.stops[plan]
	var then history
	if stops == nil {
		if then, err = w.prepare(); err != nil {
			return refs.Object{}, err
		}
	}
	if w.ledger, err = s.open(usageFile(plan.Study, plan.ID), w.end, maxUse, maxUsage); err != nil {
		return refs.Object{}, err
	}
	defer w.ledger.Close()
	// Once the stop of a version is written, it decides the result. What is left is
	// to publish it, whatever the scripts, the price or the latest version are now.
	halt := halted(stops)
	if stops == nil {
		halt, err = w.carry(ctx, then)
	} else {
		err = w.ledger.flush(w.ledger.File) // the stop may not be safe yet
	}
	// Nothing is published without a grant or after a cancellation, even when
	// nothing had to run.
	if err == nil {
		err = w.authorize()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return refs.Object{}, err
	}
	r, err := x.conclude(w.logs, used, halt)
	if err != nil {
		return refs.Object{}, err
	}
	if stops == nil {
		if err = w.note(use{Event: "stop", PriceMicros: used.cost, MS: used.ms, Stops: r.stops(w.logs)}); err != nil {
			return refs.Object{}, err
		}
	}
	if err = s.publish(resultFile(plan.Study, plan.ID, plan.Version), r); err != nil {
		return refs.Object{}, err
	}
	return s.finished(plan)
}

// prepare checks what only a version that still runs replicates needs. It gives
// what is stored about the content that an earlier process left open.
func (w *work) prepare() (history, error) {
	s := w.store
	err := s.current(w.ref)
	if err == nil {
		w.scripts, err = s.scripts(w.setup)
	}
	if u := w.account.open; err == nil && u != nil && u.Binding != w.binding {
		x, err := s.load(u.Source)
		if err != nil {
			return history{}, err
		}
		return s.history(x)
	}
	return w.history, err
}

// carry settles what an earlier process left and runs what is missing. It returns
// the cap that ends the plan, if one is reached.
func (w *work) carry(ctx context.Context, then history) (halt string, err error) {
	if err = w.recover(then); err != nil {
		return "", err
	}
	// Other versions may have used more of all this since the plan was saved.
	used := w.account.of(w.binding)
	if err = w.room(used); err == nil {
		err = w.fitting(w.ref, w.ledger.end, used, spare/2)
	}
	for _, st := range w.streams {
		if err != nil || halt != "" {
			break
		}
		halt, err = w.fill(ctx, st)
	}
	return halt, err
}

func (w *work) authorize() (err error) {
	w.price, err = w.store.Jobs.Authorize(w.job, w.task())
	return err
}

// fill runs the replicates that a stream still lacks. It returns the cap that
// ends the plan, if one is reached.
func (w *work) fill(ctx context.Context, st stream) (string, error) {
	t := w.tally(st, w.logs[st.key])
	log, err := w.store.open(w.log(st.key), w.ends[st.key], maxLine, maxLog)
	if err != nil {
		return "", err
	}
	defer log.Close()
	for t.ended() == "" {
		if t.reps%batch == 0 {
			if err = w.authorize(); err == nil && w.price < 0 {
				err = invalid("price_micros")
			}
			if err != nil {
				return "", err
			}
		}
		r, ok := w.logs[st.key][t.reps+1]
		if !ok {
			halt := ""
			if r, halt, err = w.next(ctx, log, st, t.reps+1); err != nil || halt != "" {
				return halt, err
			}
		}
		t.add(r)
	}
	return "", nil
}

// next runs one replicate within what is left of the caps and stores it.
func (w *work) next(ctx context.Context, log *writer, st stream, rep int) (r Rep, halt string, err error) {
	if err = ctx.Err(); err != nil {
		return r, "", err
	}
	used := w.account.of(w.binding)
	left := int64(w.plan.Caps.Minutes)*60_000 - used.ms
	if w.price > w.plan.Caps.CostMicros-used.cost {
		return r, stopCost, nil
	}
	if left <= 0 {
		return r, stopMinutes, nil
	}
	digest, err := w.store.digest(w.setup, w.ref, st, rep)
	if err != nil {
		return r, "", err
	}
	if w.ledger.end+spare/2 > w.ledger.limit { // the entries of this one, and the stop
		return r, "", errFull
	}
	start := time.Now()
	if err = w.note(use{Event: "start", Job: w.job, Stream: st.key, Rep: rep, At: start.UTC().Format(time.RFC3339Nano), PriceMicros: w.price, LimitMS: w.limit(left)}); err != nil {
		return r, "", err
	}
	limited, cancel := context.WithTimeout(ctx, time.Duration(left)*time.Millisecond)
	defer cancel()
	run := w.store.run
	if run == nil {
		run = func(_ *setup, st stream, rep int) (Rep, error) { return w.replicate(limited, st, rep) }
	}
	r, err = run(w.setup, st, rep)
	if errors.Is(err, ErrRunning) {
		return r, "", err // the account stays open, and the next process clears the job
	}
	// What was cut off says nothing about the script. It is run again later.
	if limited.Err() != nil {
		if err = ctx.Err(); err == nil {
			halt = stopMinutes
		}
	}
	stored := err == nil && halt == ""
	if stored {
		r.Source, r.Stream, r.Rep, r.Manifest = w.ref, st.key, rep, digest
		r.Seal = r.sealed()
		// Without the line nobody knows here whether it was stored. That is for
		// the next process to find out.
		if err = log.append(r); err != nil {
			return r, "", err
		}
		w.logs[st.key][rep] = r
	}
	end := use{Event: "end", Stream: st.key, Rep: rep, MS: min(time.Since(start).Milliseconds(), maxMS), Settled: stored}
	return r, halt, errors.Join(err, w.note(end))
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
	out, left := map[string][]byte{}, int64(maxScripts)
	for _, f := range x.manifest.Files {
		if f.Role == "input" {
			continue
		}
		b, err := script(root, f.Path, left)
		if err != nil {
			return nil, err
		}
		left -= int64(len(b))
		if vfs.Hash(b) != f.SHA256 {
			return nil, fmt.Errorf("%w：%s", refs.ErrDigest, f.Path)
		}
		out[f.Path] = b
	}
	decl, given := out[declaration]
	if !given {
		if int64(len(x.analysis.Decl)) > left {
			return nil, invalid("analysis.files." + declaration)
		}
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

func script(root *os.Root, name string, left int64) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !i.Mode().IsRegular() || i.Size() > min(maxScript, left) {
		return nil, invalid("analysis.files." + name)
	}
	return io.ReadAll(f)
}

// declaration is where the reader of model reports looks for the declaration.
const declaration = "model.json"

// template completes the manifest of the analysis but for the digests of the
// generated files. It differs from the one of a real run in having no reference.
func (x *setup) template() error {
	list := []design.Input{}
	for _, name := range files {
		list = append(list, design.Input{Path: name, SHA256: strings.Repeat("0", 64)})
	}
	b, err := design.Manifest(x.analysis, list)
	if err != nil {
		return err
	}
	if json.Unmarshal(b, &x.base) != nil || json.Unmarshal(x.base["files"], &x.sources) != nil {
		return refs.ErrDamaged
	}
	if !slices.ContainsFunc(x.manifest.Files, func(f baseline.Source) bool { return f.Path == declaration }) {
		x.sources = append(x.sources, map[string]any{"path": declaration, "role": "support", "sha256": vfs.Hash(x.analysis.Decl)})
	}
	x.base["reference"] = json.RawMessage(`{"kind":"none"}`)
	return nil
}

// marked is the manifest of one replicate.
func (x *setup) marked(source refs.Ref, st stream, rep int, inputs map[string][]byte) ([]byte, error) {
	list := []map[string]any{}
	for _, f := range x.sources {
		if f["role"] == "input" {
			f = maps.Clone(f)
			f["sha256"] = vfs.Hash(inputs[f["path"].(string)])
		}
		list = append(list, f)
	}
	m := map[string]any{}
	for name, v := range x.base {
		m[name] = v
	}
	m["files"], m["simulated"] = list, mark(source, st, rep)
	return refs.Canonical(m)
}

func mark(r refs.Ref, st stream, rep int) baseline.Simulation {
	return baseline.Simulation{Plan: baseline.Plan{Study: baseline.PlanStudy{ID: r.Study.ID, Synthetic: r.Study.Synthetic}, Kind: r.Kind, ID: r.ID, Version: r.Version, SHA256: r.SHA256},
		Scenario: st.key, Rep: rep}
}

// replicate runs the command of the analysis on data of its own, in the same
// layout as a real run. The folder goes once its outcome is known: the plan can
// make it again.
func (w *work) replicate(ctx context.Context, st stream, rep int) (out Rep, err error) {
	root, dir := w.store.root(), w.folder()
	if err = w.empty(); err != nil {
		return out, err
	}
	inputs := st.world.generate(*w.plan.Seed, st.key, rep)
	manifest, err := w.marked(w.ref, st, rep, inputs)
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
			err = errors.Join(err, w.empty())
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
		if *m != mark(w.ref, st, rep) || sha != out.Manifest {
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

// oversized adds up what the commands of a replicate wrote or printed, before any
// of it is read. Their inputs and scripts are in the archive too, but are not theirs.
func oversized(dir string) (bool, error) {
	total := int64(0)
	for _, part := range []string{"outputs", "logs"} {
		err := filepath.WalkDir(filepath.Join(dir, part), func(_ string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			i, err := e.Info()
			if err == nil {
				total += i.Size()
			}
			return err
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return total > maxOutput, nil
}
