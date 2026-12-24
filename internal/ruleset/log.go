package ruleset

import (
	"bytes"
	"encoding/json"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// logEnd says what a log had come to with its last line. It is stored apart from
// the log and by the same change. A log that has lost its last lines still looks
// whole, and what is missing could be a withdrawal, so nobody reads one without it.
type logEnd struct {
	Seq    int    `json:"seq"`
	SHA256 string `json:"sha256"` // of all lines
}

const logEndKind = "rule_log_end"

func endOf(lines []json.RawMessage) logEnd {
	list := [][]byte{}
	for _, l := range lines {
		list = append(list, l)
	}
	return logEnd{len(list), fs.Hash(bytes.Join(list, []byte("\n")))}
}

// whole reads a log of this study, or of one beside it, and refuses one that is
// not as it was written.
func (r *Reader) whole(study refs.Study, kind, id string) ([]json.RawMessage, error) {
	v, err := r.Beside(study)
	if err != nil {
		return nil, err
	}
	lines, err := v.Lines(kind, id)
	if err != nil {
		return nil, err
	}
	o, err := v.Latest(logEndKind, logName(kind, id))
	if kind != listKind { // where that is gone, all that is stored is on no list
		o, err = r.held(study, logEndKind, logName(kind, id), refs.Last, o, err)
	}
	if isMissing(err) && len(lines) == 0 {
		return nil, nil
	}
	if isMissing(err) {
		return nil, refs.ErrDamaged
	}
	if err != nil {
		return nil, err
	}
	if end, err := refs.Read[logEnd](o); err != nil || end != endOf(lines) {
		return nil, refs.ErrDamaged
	}
	return lines, nil
}

// seal says how a log ends now. It comes once in a change, after all its lines.
func (r *Reader) seal(tx *refs.Tx, kind, id string) error {
	lines, err := tx.Lines(kind, id)
	if err != nil {
		return err
	}
	base := 0
	if o, err := tx.Latest(logEndKind, logName(kind, id)); err == nil {
		base = o.Ref.Version
	} else if !isMissing(err) {
		return err
	}
	o, err := tx.Put(logEndKind, logName(kind, id), base, endOf(lines))
	if err != nil || kind == listKind {
		return err
	}
	return r.enlist(tx, Stored{Ref: o.Ref})
}

func logName(kind, id string) string {
	if id == refs.Sole {
		return kind // the only log of its kind
	}
	return id
}

// line reads one line of a log. A member that is not there would count as nothing
// at all, such as a scope without any limit, so each has to be there.
func line[T any](b json.RawMessage) (T, error) {
	var x T
	err := fs.Decode(b, &x)
	if again, _ := refs.Canonical(x); err != nil || !bytes.Equal(again, b) {
		return x, refs.ErrDamaged
	}
	return x, nil
}
