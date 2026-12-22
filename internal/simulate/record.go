package simulate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path"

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

// Rep is what one replicate gave. Class names the error, or what the report
// lacks. Cost and time count against the caps and are no part of a result.
type Rep struct {
	Binding    string   `json:"binding"`
	Stream     string   `json:"stream"`
	Rep        int      `json:"rep"`
	Manifest   string   `json:"manifest"`
	Outcome    string   `json:"outcome"`
	Class      string   `json:"class"`
	Flags      []string `json:"flags"`
	Terms      []Term   `json:"terms"`
	CostMicros int64    `json:"cost_micros"`
	MS         int64    `json:"ms"`
}

func (x *setup) log(key string) string {
	return path.Join(home(x.ref.Study, x.ref.ID), "reps", x.binding[:32], fs.Hash([]byte(key))[:32]+".jsonl")
}

const maxLog = 128 << 20

// reps reads the replicates of a stream. A line belongs to this plan by its
// binding, which covers the analysis, the seed and the generator. The replicates
// may be in any order. What follows the last line break was never finished.
func (s *Store) reps(x *setup, key string) (map[int]Rep, int64, error) {
	out := map[int]Rep{}
	data, err := s.read(x.log(key), maxLog)
	if errors.Is(err, os.ErrNotExist) {
		return out, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	end := bytes.LastIndexByte(data, '\n') + 1
	for line := range bytes.Lines(data[:end]) {
		var r Rep
		if fs.Decode(bytes.TrimSuffix(line, []byte{'\n'}), &r) != nil || !r.belongs(x, key) {
			return nil, 0, refs.ErrDamaged
		}
		if _, twice := out[r.Rep]; twice {
			return nil, 0, refs.ErrDamaged
		}
		out[r.Rep] = r
	}
	return out, int64(end), nil
}

func (r Rep) belongs(x *setup, key string) bool {
	usable := r.Outcome == Estimated && len(r.Terms) == 1+len(x.others()) && r.Class == ""
	for _, t := range r.Terms {
		usable = usable && t.SE > 0
	}
	return r.Binding == x.binding && r.Stream == key && r.Rep > 0 && r.Rep <= most && r.CostMicros >= 0 && r.MS >= 0 &&
		(usable || one(r.Outcome, Failed, TimedOut, NoEstimate) && r.Class != "" && len(r.Terms) == 0)
}

// writer adds replicates to the log of one stream.
type writer struct {
	*os.File
	end   int64
	flush func(*os.File) error
}

// open makes a log ready to go on after its last complete line.
func (s *Store) open(name string, end int64) (*writer, error) {
	if err := s.folder(path.Dir(name)); err != nil {
		return nil, err
	}
	f, err := fs.File(s.root(), name, os.O_CREATE|os.O_WRONLY)
	if err != nil {
		return nil, err
	}
	w := &writer{f, end, s.flush}
	if w.flush == nil {
		w.flush = (*os.File).Sync
	}
	if err = errors.Join(f.Truncate(end), fs.Sync(s.root(), path.Dir(name))); err != nil {
		f.Close()
		return nil, err
	}
	return w, nil
}

// append stores one replicate for good before the next one starts.
func (w *writer) append(r Rep) error {
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if _, err = w.WriteAt(line, w.end); err == nil {
		err = w.flush(w.File)
	}
	w.end += int64(len(line))
	return err
}
