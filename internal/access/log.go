package access

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const (
	license   = "license"
	revoke    = "revoke"
	expired   = "expired"
	restore   = "restore"
	withdrawn = "withdrawn"
)

// Entry is one line of the log of a study. The researcher writes all of them,
// except that the core notes when a license has expired.
type Entry struct {
	Seq     int      `json:"seq"`
	Type    string   `json:"type"`
	Subject *Subject `json:"subject,omitempty"`
	*Keep
	ExpiresAt *time.Time  `json:"expires_at"` // of a license, or nil if it has no date
	Basis     string      `json:"basis,omitempty"`
	Reason    string      `json:"reason,omitempty"`
	License   int         `json:"license,omitempty"` // the line that expired
	Settles   int         `json:"settles,omitempty"` // the revocation that is over
	RequestID string      `json:"request_id,omitempty"`
	By        *refs.Actor `json:"by,omitempty"`
	At        time.Time   `json:"at"`
}

func home(study refs.Study, name string) string { return path.Join("access", study.Dir(), name) }

// book is the log of one study with what follows from it now.
type book struct {
	study refs.Study
	lines []Entry
	end   end // as it is on disk
	now   time.Time
}

// end tells how far the log of a study goes and which erasures were decided, so
// that what is lost or changed is missed. It is written after them and read before them,
// and can only be behind. It lies apart from them in case the folder is lost.
type end struct {
	Lines    int       `json:"lines"`
	SHA256   string    `json:"sha256"` // of these lines
	Erasures []decided `json:"erasures"`
}

// decided is an erasure that was decided, with the digest of the whole intent.
type decided struct {
	Folder string `json:"folder"`
	SHA256 string `json:"intent_sha256"`
}

const endDir = "access-ends"

func endFile(study refs.Study) string { return path.Join(endDir, study.Dir(), "end.json") }

// stamp tells one state of the records of a study from another without reading them. A
// line makes the log longer and an erasure the end, so a change shows even where the
// disk keeps only rough times. An interrupted one can have changed only the log.
type stamp struct{ end, log state }

type state struct {
	size            int64
	mode            os.FileMode
	written, change syscall.Timespec
}

func (s *Store) stamp(study refs.Study) (stamp, error) {
	of := func(name string) (state, error) {
		at, e := s.Work.Lstat(name)
		if errors.Is(e, os.ErrNotExist) {
			return state{}, nil
		} else if e != nil {
			return state{}, e
		} else if !at.Mode().IsRegular() {
			return state{}, refs.ErrDamaged
		}
		x := at.Sys().(*syscall.Stat_t)
		return state{at.Size(), at.Mode(), x.Mtimespec, x.Ctimespec}, nil
	}
	end, e := of(endFile(study))
	log, late := of(home(study, "log.jsonl"))
	return stamp{end, log}, errors.Join(e, late)
}

func (s *Store) end(study refs.Study) (end, error) {
	var x end
	e := load(s.Work, endFile(study), &x)
	if errors.Is(e, os.ErrNotExist) {
		return x, nil
	}
	if e == nil && (x.Lines < 1 || x.Erasures == nil || !digest(x.SHA256)) {
		e = refs.ErrDamaged
	}
	return x, e
}

func encode(lines []Entry) ([]byte, error) {
	var out bytes.Buffer
	for _, x := range lines {
		raw, e := json.Marshal(x)
		if e != nil {
			return nil, refs.ErrInvalid
		}
		out.Write(append(raw, '\n'))
	}
	return out.Bytes(), nil
}

// mark brings the end up to date. It can be behind after an interruption.
func (s *Store) mark(b *book) error {
	if len(b.lines) == 0 {
		return nil
	}
	list, e := s.intents(b.study, b.end)
	if e != nil {
		return e
	}
	text, e := encode(b.lines)
	if e != nil {
		return e
	}
	now := end{len(b.lines), fs.Hash(text), []decided{}}
	for _, it := range list {
		now.Erasures = append(now.Erasures, decided{it.folder(), it.SHA256})
	}
	if now.Lines == b.end.Lines && now.SHA256 == b.end.SHA256 && slices.Equal(now.Erasures, b.end.Erasures) {
		return nil
	}
	if e = s.save(s.Work, endFile(b.study), now); e == nil {
		b.end = now
	}
	return e
}

// read gives the log as it is on disk, and nothing if it ends too early.
func (s *Store) read(study refs.Study) ([]Entry, end, error) {
	if e := s.wired(); e != nil {
		return nil, end{}, e
	}
	if !fs.ID(study.ID) {
		return nil, end{}, refs.ErrInvalid
	}
	mark, e := s.end(study)
	if e != nil {
		return nil, mark, e
	}
	lines, e := s.lines(study)
	if e != nil {
		return nil, mark, e
	}
	if len(lines) < mark.Lines || mark.Lines == 0 && len(lines) > 1 {
		return nil, mark, refs.ErrDamaged
	}
	if mark.Lines > 0 {
		if text, e := encode(lines[:mark.Lines]); e != nil || fs.Hash(text) != mark.SHA256 {
			return nil, mark, refs.ErrDamaged
		}
	}
	return lines, mark, nil
}

// lines reads the log. It is replaced as a whole with each line, so a part of a
// line is damage and not an interrupted write.
func (s *Store) lines(study refs.Study) ([]Entry, error) {
	name := home(study, "log.jsonl")
	if _, e := fs.Dir(s.Work, false, "access", study.Dir()); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	f, e := fs.File(s.Work, name, os.O_RDONLY)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, e
	}
	defer f.Close()
	data, e := io.ReadAll(f)
	if e != nil {
		return nil, e
	}
	text, whole := bytes.CutSuffix(data, []byte{'\n'})
	if !whole {
		return nil, refs.ErrDamaged
	}
	var out []Entry
	for line := range bytes.SplitSeq(text, []byte{'\n'}) {
		var x Entry
		if e = exact(line, &x); e != nil {
			return nil, e
		}
		if x.Seq != len(out)+1 || !x.follows(study, out) {
			return nil, fmt.Errorf("%w：第 %d 笔", refs.ErrDamaged, len(out)+1)
		}
		out = append(out, x)
	}
	return out, nil
}

// follows says whether the line can stand after the others.
func (x Entry) follows(study refs.Study, before []Entry) bool {
	if n := len(before); x.At.IsZero() || n > 0 && x.At.Before(before[n-1].At) {
		return false
	}
	written := x.By != nil && x.By.IsResearcher() && fs.ID(x.RequestID)
	about := x.Subject != nil && x.Subject.check(study) == nil && x.Keep != nil
	if x.ExpiresAt != nil && x.Type != license {
		return false
	}
	at := func(n int, kind string) bool { return n > 0 && n <= len(before) && before[n-1].Type == kind }
	switch x.Type {
	case license:
		return written && about && strings.TrimSpace(x.Basis) != ""
	case revoke:
		return written && about && x.Reason == withdrawn
	case expired:
		return at(x.License, license) && before[x.License-1].ExpiresAt != nil
	case restore:
		return written && at(x.Settles, revoke) && !settled(before, x.Settles)
	}
	return false
}

func settled(lines []Entry, seq int) bool {
	return slices.ContainsFunc(lines, func(x Entry) bool { return x.Type == restore && x.Settles == seq })
}

// open reads the log of a study and what time it is for it.
func (s *Store) open(study refs.Study) (*book, error) {
	lines, end, e := s.read(study)
	if e != nil {
		return nil, unknown("许可记录", e)
	}
	now, e := s.time(study, lines)
	if e != nil {
		return nil, unknown("时间记录", e)
	}
	return &book{study, lines, end, now}, nil
}

// all opens the log of every study that has one.
func (s *Store) all() ([]*book, error) {
	if e := s.wired(); e != nil {
		return nil, e
	}
	list, e := s.studies()
	if e != nil {
		return nil, unknown("许可记录", e)
	}
	var out []*book
	for _, study := range list {
		b, e := s.open(study)
		if e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, nil
}

// readable refuses if the log or the clock of any study is damaged, and writes
// nothing.
func (s *Store) readable() error {
	list, e := s.studies()
	if e != nil {
		return unknown("许可记录", e)
	}
	for _, study := range list {
		lines, _, e := s.read(study)
		if e == nil && len(lines) > 0 {
			_, e = s.seen(study)
		}
		if e != nil {
			return unknown("许可记录或时间记录", e)
		}
	}
	return nil
}

// studies lists the studies with records, also one whose folder was lost.
func (s *Store) studies() ([]refs.Study, error) {
	ended, e := fs.Studies(s.Work, endDir)
	if e != nil {
		return nil, e
	}
	dirs, e := fs.Studies(s.Work, "access")
	if e != nil {
		return nil, e
	}
	var out []refs.Study
	for _, dir := range sorted(append(ended, dirs...)) {
		id, synthetic, _ := fs.ParseStudy(dir)
		out = append(out, refs.Study{ID: id, Synthetic: synthetic})
	}
	return out, nil
}

// ends lists the permissions that are over. A revocation counts until it is
// settled, and says itself what may stay. The date of the last license counts
// where there is none.
func (b *book) ends() []End {
	last, order, open := map[mark]Entry{}, []mark{}, map[mark][]End{}
	for _, x := range b.lines {
		if x.Subject == nil {
			continue
		}
		m := markOf(x.Subject.ref(b.study))
		if !slices.Contains(order, m) {
			order = append(order, m)
		}
		if x.Type == license {
			last[m] = x
		} else if !settled(b.lines, x.Seq) {
			open[m] = append(open[m], End{Seq: x.Seq, Study: b.study, Subject: *x.Subject, At: x.At, Reason: withdrawn, Keep: *x.Keep})
		}
	}
	var out []End
	for _, m := range order {
		x, licensed := last[m]
		if len(open[m]) == 0 && licensed && b.over(x) {
			open[m] = []End{{Seq: b.noted(x.Seq), Study: b.study, Subject: *x.Subject, At: *x.ExpiresAt, Reason: expired, Keep: *x.Keep}}
		}
		for _, end := range open[m] {
			if licensed {
				end.License = &Licensed{x.Seq, *x.Keep, x.ExpiresAt, fs.Hash([]byte(x.Basis))}
			}
			out = append(out, end)
		}
	}
	return out
}

func (b *book) over(x Entry) bool {
	return x.Type == license && x.ExpiresAt != nil && !b.now.Before(*x.ExpiresAt)
}

// next is the first date after now that a license names, or zero.
func (b *book) next() (out time.Time) {
	for _, x := range b.lines {
		if x.ExpiresAt != nil && !b.over(x) && (out.IsZero() || x.ExpiresAt.Before(out)) {
			out = *x.ExpiresAt
		}
	}
	return out
}

// lifted says whether a line that ended a permission does so no more. A withdrawal
// has to be settled, and a date to be followed by a license that still runs. A line
// that is neither is damage.
func (b *book) lifted(seq int) (bool, error) {
	if seq < 1 || seq > len(b.lines) {
		return false, refs.ErrDamaged
	}
	switch x := b.lines[seq-1]; x.Type {
	case revoke:
		return settled(b.lines, seq), nil
	case expired:
		old := b.lines[x.License-1]
		for _, y := range slices.Backward(b.lines) {
			if y.Type == license && markOf(y.Subject.ref(b.study)) == markOf(old.Subject.ref(b.study)) {
				return !b.over(y), nil
			}
		}
	}
	return false, refs.ErrDamaged
}

// noted is the line that says that a license expired, or zero.
func (b *book) noted(seq int) int {
	i := slices.IndexFunc(b.lines, func(x Entry) bool { return x.Type == expired && x.License == seq })
	return i + 1
}

// LogLocked returns the whole log of a study, with every expiry up to now.
func (s *Store) LogLocked(study refs.Study) ([]Entry, error) {
	b, e := s.current(study)
	if e != nil {
		return nil, e
	}
	return b.lines, nil
}

// current opens a log and writes down what has expired.
func (s *Store) current(study refs.Study) (*book, error) {
	b, e := s.open(study)
	if e != nil {
		return nil, e
	}
	return b, s.note(b)
}

func (s *Store) note(b *book) error {
	var due []Entry
	for _, x := range b.lines {
		if b.over(x) && b.noted(x.Seq) == 0 {
			due = append(due, Entry{Type: expired, License: x.Seq})
		}
	}
	return s.append(b, due...)
}

func (s *Store) append(b *book, list ...Entry) error {
	if e := s.mark(b); e != nil || len(list) == 0 {
		return e // the end is never more than one step behind
	}
	lines := slices.Clone(b.lines)
	for _, x := range list {
		x.Seq, x.At = len(lines)+1, b.now
		if !x.follows(b.study, lines) {
			return refs.ErrInvalid
		}
		lines = append(lines, x)
	}
	text, e := encode(lines)
	if e == nil && len(b.lines) == 0 {
		e = s.save(s.Work, home(b.study, "clock.json"), highWater{b.now})
	}
	if e == nil {
		e = s.replace(s.Work, home(b.study, "log.jsonl"), text)
	}
	if e != nil {
		return e
	}
	b.lines = lines
	return s.mark(b)
}

// write adds one line of the researcher with the locks of all studies. Whoever
// publishes under one of them has then either finished or asks after this line. The
// same request gets the line that it wrote before.
func (s *Store) write(study refs.Study, by refs.Actor, x Entry, allowed func(*book) error) (out Entry, e error) {
	if !by.IsResearcher() {
		return out, refs.ErrIdentity
	}
	if !fs.ID(study.ID) || !fs.ID(x.RequestID) {
		return out, refs.ErrInvalid
	}
	if e = s.wired(s.Hold != nil); e != nil {
		return out, e
	}
	e = s.Hold(func() (e error) { out, e = s.add(study, by, x, allowed); return e })
	return out, e
}

// add is write under the locks.
func (s *Store) add(study refs.Study, by refs.Actor, x Entry, allowed func(*book) error) (Entry, error) {
	if e := s.wired(x.Subject == nil || x.Subject.Kind != kindRun || s.Origins != nil); e != nil {
		return Entry{}, e
	}
	x.By = &by
	x, _, e := fixed(x)
	if e != nil {
		return Entry{}, refs.ErrInvalid
	}
	b, e := s.current(study)
	if e != nil {
		return Entry{}, e
	}
	for _, old := range b.lines {
		if old.RequestID != x.RequestID {
			continue
		}
		x.Seq, x.At = old.Seq, old.At
		if fs.Digest(x) != fs.Digest(old) {
			return Entry{}, refs.ErrConflict
		}
		return old, nil
	}
	if allowed != nil {
		if e = allowed(b); e != nil {
			return Entry{}, e
		}
	}
	if e = s.append(b, x); e != nil {
		return Entry{}, e
	}
	return b.lines[len(b.lines)-1], nil
}

type LicenseRequest struct {
	RequestID string  `json:"request_id"`
	Subject   Subject `json:"subject"`
	Keep
	ExpiresAt *time.Time `json:"expires_at"`
	Basis     string     `json:"basis"`
}

// LicenseLocked records a permission. A new one takes the place of the one
// before, also after its date, but does not settle a revocation.
func (s *Store) LicenseLocked(study refs.Study, by refs.Actor, q LicenseRequest) (Entry, error) {
	if q.ExpiresAt != nil {
		q.ExpiresAt = new(q.ExpiresAt.UTC())
	}
	return s.write(study, by, Entry{Type: license, Subject: &q.Subject, Keep: &q.Keep, ExpiresAt: q.ExpiresAt, Basis: q.Basis, RequestID: q.RequestID}, s.belongs(q.Subject))
}

// belongs lets a permission for a run only be written in the study of the run,
// because nobody would look for it in another one. A run of which no record names
// a study is compared with all of them.
func (s *Store) belongs(x Subject) func(*book) error {
	return func(b *book) error {
		if e := x.check(b.study); e != nil || x.Kind != kindRun {
			return e
		}
		of, e := s.Study(x.Ref.ID)
		if e == nil && of != nil && *of != b.study {
			e = ErrStudy
		}
		return e
	}
}

type RevokeRequest struct {
	RequestID string  `json:"request_id"`
	Subject   Subject `json:"subject"`
	Keep
}

// RevokeLocked withdraws a permission. Every check that begins after it returns
// refuses.
func (s *Store) RevokeLocked(study refs.Study, by refs.Actor, q RevokeRequest) (Entry, error) {
	return s.write(study, by, Entry{Type: revoke, Reason: withdrawn, Subject: &q.Subject, Keep: &q.Keep, RequestID: q.RequestID}, s.belongs(q.Subject))
}

type RestoreRequest struct {
	RequestID string `json:"request_id"`
	Settles   int    `json:"settles"`
}

// RestoreLocked settles one revocation. The others of the same subject stay.
func (s *Store) RestoreLocked(study refs.Study, by refs.Actor, q RestoreRequest) (Entry, error) {
	return s.write(study, by, Entry{Type: restore, Settles: q.Settles, RequestID: q.RequestID}, func(b *book) error {
		switch n := q.Settles; {
		case n < 1 || n > len(b.lines):
			return refs.ErrNotFound
		case b.lines[n-1].Type == expired:
			return ErrExpired
		case b.lines[n-1].Type != revoke || settled(b.lines, n):
			return ErrSettled
		}
		return nil
	})
}
