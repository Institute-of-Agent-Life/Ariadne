package record

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// See lists what the researcher had opened in a study, each object with its last
// view. It reads the lines of the session log that are complete, and so needs
// neither the lock nor the repair that the session itself does.
func See(r *os.Root, study Study) (*Seen, error) {
	out := &Seen{Objects: []Viewed{}}
	if !fs.ID(study.ID) {
		return nil, ErrInvalid
	}
	if _, e := fs.Studies(r, "sessions"); e != nil {
		return nil, e
	}
	f, e := fs.File(r, "sessions/"+refs.Study(study).Dir()+"/activity.jsonl", os.O_RDONLY)
	if errors.Is(e, os.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	data, e := io.ReadAll(f)
	if e != nil {
		return nil, e
	}
	last := map[Viewed]int64{}
	for {
		line, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok {
			break
		}
		data = rest
		var ev struct {
			Seq   int64
			Type  string
			Study Study
			Pos   *struct{ Place Viewed }
		}
		if json.Unmarshal(line, &ev) != nil || ev.Seq != out.Events+1 || ev.Study != study {
			return nil, ErrDamaged
		}
		out.Events = ev.Seq
		if ev.Type == "view" && ev.Pos != nil {
			ev.Pos.Place.Seq = 0
			last[ev.Pos.Place] = ev.Seq
		}
	}
	for v, seq := range last {
		v.Seq = seq
		out.Objects = append(out.Objects, v)
	}
	slices.SortFunc(out.Objects, func(a, b Viewed) int { return int(a.Seq - b.Seq) })
	return out, nil
}
