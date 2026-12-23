package simulate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// The ways in which a replicate ends. Only the first counts as valid.
const (
	Estimated  = "estimated"
	Failed     = "failed"
	TimedOut   = "timed_out"
	NoEstimate = "no_estimate"
)

// Term is the estimate of one term. No degrees of freedom mean the normal
// distribution.
type Term struct {
	Term     string     `json:"term"`
	Estimate float64    `json:"estimate"`
	SE       float64    `json:"se"`
	DF       *float64   `json:"df"`
	CI       [2]float64 `json:"ci"`
}

// Rep is what one replicate gave. Source is the version of the plan that ran it.
// Class names the error, or what the report lacks. Seal is the digest of the rest,
// so a line that was changed or put together does not count.
type Rep struct {
	Source   refs.Ref `json:"source"`
	Stream   string   `json:"stream"`
	Rep      int      `json:"rep"`
	Manifest string   `json:"manifest"`
	Outcome  string   `json:"outcome"`
	Class    string   `json:"class"`
	Flags    []string `json:"flags"`
	Terms    []Term   `json:"terms"`
	Seal     string   `json:"seal"`
}

func (r Rep) sealed() string {
	r.Seal = ""
	return fs.Digest(r)
}

// A log holds each replicate once, so with these limits it can always be read.
const (
	maxLine = 64 << 10
	maxLog  = most * maxLine
)

func logFile(study refs.Study, id, binding, key string) string {
	return path.Join(home(study, id), "reps", binding[:32], fs.Hash([]byte(key))[:32]+".jsonl")
}

func (x *setup) log(key string) string {
	return logFile(x.ref.Study, x.ref.ID, x.binding, key)
}

// lines reads a file of JSON lines, none longer than limit, and gives the length
// of its complete lines. What follows the last line break was never finished.
func lines[T any](s *Store, name string, limit int, size int64, each func(T) error) (int64, error) {
	f, err := s.file(name)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	i, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if i.Size() > size {
		return 0, refs.ErrDamaged
	}
	end, r := int64(0), bufio.NewReaderSize(f, limit)
	for {
		line, err := r.ReadSlice('\n')
		if err == io.EOF {
			return end, nil
		}
		if err == bufio.ErrBufferFull {
			return 0, refs.ErrDamaged
		}
		if err != nil {
			return 0, err
		}
		end += int64(len(line))
		var v T
		if fs.Decode(bytes.TrimSuffix(line, []byte{'\n'}), &v) != nil {
			return 0, refs.ErrDamaged
		}
		if err = each(v); err != nil {
			return 0, err
		}
	}
}

// reps reads the replicates of a stream that this version of the plan may use:
// its own and those of former versions with the same content. They may be in any
// order. Each is checked against the manifest that its plan gives for it.
func (s *Store) reps(x *setup, st stream) (map[int]Rep, int64, error) {
	out, seen, sources := map[int]Rep{}, map[int]bool{}, map[refs.Ref]bool{}
	end, err := lines(s, x.log(st.key), maxLine, maxLog, func(r Rep) error {
		if r.Stream != st.key || r.Rep < 1 || r.Rep > most || seen[r.Rep] || r.Seal != r.sealed() {
			return refs.ErrDamaged
		}
		seen[r.Rep] = true
		if r.Source.Version > x.ref.Version {
			return nil // a later version went on from here
		}
		if !sources[r.Source] {
			if err := s.related(x, r.Source); err != nil {
				return err
			}
			sources[r.Source] = true
		}
		digest, err := s.digest(x, r.Source, st, r.Rep)
		if err != nil {
			return err
		}
		if r.Manifest != digest || !x.composed(r) {
			return refs.ErrDamaged
		}
		out[r.Rep] = r
		return nil
	})
	return out, end, err
}

// related accepts this version of the plan and former ones with its content.
func (s *Store) related(x *setup, source refs.Ref) error {
	if source == x.ref {
		return nil
	}
	_, binding, err := s.origin(x.ref.Study, x.ref.ID, source)
	if err == nil && (source.Version >= x.ref.Version || binding != x.binding) {
		err = refs.ErrDamaged
	}
	return err
}

// origin finds the version of a plan that a line names, and its binding.
func (s *Store) origin(study refs.Study, id string, source refs.Ref) (Plan, string, error) {
	if source.Study != study || source.Kind != planKind || source.ID != id {
		return Plan{}, "", refs.ErrDamaged
	}
	o, err := s.Resolve(source)
	if err != nil {
		return Plan{}, "", errors.Join(refs.ErrDamaged, err)
	}
	p, err := refs.Read[Plan](o)
	if err != nil {
		return p, "", errors.Join(refs.ErrDamaged, err)
	}
	binding, err := p.binding()
	return p, binding, err
}

type material struct {
	source refs.Ref
	key    string
	rep    int
}

// digest makes the manifest of a replicate again. A plan never changes, so what
// was found once is kept.
func (s *Store) digest(x *setup, source refs.Ref, st stream, rep int) (string, error) {
	at := material{source, st.key, rep}
	if known, ok := s.digests.Load(at); ok {
		return known.(string), nil
	}
	b, err := x.marked(source, st, rep, st.world.generate(*x.plan.Seed, st.key, rep))
	if err != nil {
		return "", err
	}
	digest := fs.Hash(b)
	s.digests.Store(at, digest)
	return digest, nil
}

// composed checks that a replicate holds what its outcome calls for.
func (x *setup) composed(r Rep) bool {
	if len(r.Flags) > maxNames || x.terms == "" && len(r.Flags) > 0 || slices.ContainsFunc(r.Flags, func(f string) bool { return !clear(f) }) {
		return false
	}
	if r.Outcome != Estimated {
		return one(r.Outcome, Failed, TimedOut, NoEstimate) && r.Class != "" && len(r.Class) <= maxClass && len(r.Terms) == 0
	}
	left := append([]string{x.analysis.Primary.Contrast.Term}, x.others()...)
	if r.Class != "" || len(r.Terms) != len(left) || r.Terms[0].Term != left[0] {
		return false
	}
	for _, t := range r.Terms {
		i := slices.Index(left, t.Term)
		if i < 0 || !(t.SE > 0) || t.DF != nil && !(*t.DF >= fewDF) || !(t.CI[0] <= t.Estimate && t.Estimate <= t.CI[1]) {
			return false
		}
		left = slices.Delete(left, i, i+1)
	}
	return true
}

// writer adds lines to a file that this process alone writes.
type writer struct {
	*os.File
	end         int64
	line, limit int64
	flush       func(*os.File) error
}

// open makes a file of lines ready to go on after its last complete one.
func (s *Store) open(name string, end, line, limit int64) (*writer, error) {
	if err := s.folder(path.Dir(name), true); err != nil {
		return nil, err
	}
	f, err := fs.File(s.root(), name, os.O_CREATE|os.O_WRONLY)
	if err != nil {
		return nil, err
	}
	w := &writer{f, end, line, limit, s.flush}
	if w.flush == nil {
		w.flush = (*os.File).Sync
	}
	if err = errors.Join(f.Truncate(end), fs.Sync(s.root(), path.Dir(name))); err != nil {
		f.Close()
		return nil, err
	}
	return w, nil
}

func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return b.Bytes(), err
}

var errFull = errors.New("模拟记录已达到可读取的大小上限，不能继续")

// append stores one line for good. It writes nothing that could not be read back.
func (w *writer) append(v any) error {
	b, err := encode(v)
	if err != nil {
		return err
	}
	size := int64(len(b))
	if size > w.line || w.end+size > w.limit {
		return errFull
	}
	if _, err := w.WriteAt(b, w.end); err != nil {
		return err
	}
	w.end += size
	return w.flush(w.File)
}
