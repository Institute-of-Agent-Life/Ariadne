package trial

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
)

type db struct {
	Store
	root *os.Root
	log  [][]byte // events of the study, once they have been proven whole
}

func (s Store) dir() string { return "trials/" + s.Study.Key() }
func (s Store) open() (*db, error) {
	if !storage.ID(s.Study.ID) {
		return nil, reject(Invalid, "study")
	}
	r, e := os.OpenRoot(s.Workspace)
	if e != nil {
		return nil, reject(Invalid, "workspace")
	}
	return &db{Store: s, root: r}, nil
}

func safe(e error) error {
	if e == nil {
		return nil
	}
	var v *Error
	if errors.As(e, &v) {
		return v
	}
	return reject(Invalid, "storage")
}

func (d *db) read(p string, v any) ([]byte, error) {
	b, e := storage.Read(d.root, d.dir()+"/"+p)
	if e == nil {
		e = json.Unmarshal(b, v)
	}
	return b, e
}

func (s Store) Read(p string, v any) error {
	d, e := s.open()
	if e != nil {
		return e
	}
	defer d.root.Close()
	// Every name in this tree is lower case. Another spelling would still open
	// the file on a volume that ignores case.
	if !storage.Path(p) || path.Ext(p) != ".json" || p != strings.ToLower(p) {
		return reject(Invalid, "path")
	}
	_, e = d.read(p, v)
	if errors.Is(e, fs.ErrNotExist) {
		return reject(EvidenceMissing, "path")
	}
	return safe(e)
}

type intent struct {
	RequestID string          `json:"request_id"`
	Digest    string          `json:"request_sha256"`
	Path      string          `json:"path"`
	Before    string          `json:"before"`
	Body      json.RawMessage `json:"body"`
}

func (d *db) finish(x intent) error {
	if !storage.Path(x.Path) || !storage.NewID(x.RequestID) || !json.Valid(x.Body) {
		return reject(Invalid, "intent")
	}
	p := d.dir() + "/" + x.Path
	b, e := storage.Read(d.root, p)
	if !bytes.Equal(b, x.Body) {
		if !(errors.Is(e, fs.ErrNotExist) && x.Before == "" || e == nil && x.Before == estmodel.SHA(b)) {
			return reject(Conflict, "intent")
		}
		if e = storage.Atomic(d.root, p, x.Body, e == nil, d.rename); e != nil {
			return e
		}
	}
	journal := d.dir() + "/requests/" + x.RequestID + ".json"
	if e = storage.Parents(d.root, journal, true); e != nil {
		return e
	}
	if _, e = d.root.Lstat(journal); !errors.Is(e, fs.ErrNotExist) {
		return reject(Conflict, "request_id")
	}
	if e = d.root.Rename(d.dir()+"/pending.json", journal); e != nil {
		return e
	}
	return errors.Join(storage.Sync(d.root, path.Dir(journal)), storage.Sync(d.root, d.dir()))
}

// A single pending publication permits replay across a kill either side of
// the data rename, including for mutable revisions and the materials registry.
func write[T any](s Store, req, key string, base int, value T, prepare func(*db, *T) (string, error)) (*T, error) {
	if !storage.NewID(req) || base < 0 {
		return nil, reject(Invalid, "request_id")
	}
	raw := storage.JSON([]any{key, base, value})
	if raw == nil {
		return nil, reject(Invalid, "body")
	}
	d, e := s.open()
	if e != nil {
		return nil, e
	}
	defer d.root.Close()
	l, e := storage.Lock(d.root, s.dir()+"/trial.lock", syscall.LOCK_EX)
	if e != nil {
		return nil, safe(e)
	}
	defer l.Close()
	var pending intent
	if _, e = d.read("pending.json", &pending); e == nil {
		if e = d.finish(pending); e != nil {
			return nil, safe(e)
		}
	} else if !errors.Is(e, fs.ErrNotExist) {
		return nil, safe(e)
	}
	digest := estmodel.SHA(raw)
	var old intent
	if _, e = d.read("requests/"+req+".json", &old); e == nil {
		var result T
		if old.RequestID != req || old.Digest != digest || json.Unmarshal(old.Body, &result) != nil {
			return nil, reject(Conflict, "request_id")
		}
		if e = d.kept(old.Path); e != nil {
			return nil, safe(e)
		}
		if b, e := storage.Read(d.root, s.dir()+"/"+old.Path); e != nil || !replaceable(old.Path) && !bytes.Equal(b, old.Body) {
			return nil, reject(WrongDigest, old.Path)
		}
		return &result, nil
	} else if !errors.Is(e, fs.ErrNotExist) {
		return nil, safe(e)
	}
	p, e := prepare(d, &value)
	if e != nil {
		return nil, safe(e)
	}
	// A result that was published and is gone is a gap. Another request must not
	// fill it with something else.
	if e = d.kept(p); e != nil {
		return nil, safe(e)
	}
	x := intent{req, digest, p, "", storage.JSON(value)}
	if b, err := storage.Read(d.root, s.dir()+"/"+p); err == nil {
		if !replaceable(p) {
			return nil, reject(Conflict, "id")
		}
		x.Before = estmodel.SHA(b)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, safe(err)
	}
	if e = storage.Atomic(d.root, s.dir()+"/pending.json", storage.JSON(x), false, d.rename); e != nil {
		return nil, safe(e)
	}
	if e = d.finish(x); e != nil {
		return nil, safe(e)
	}
	return &value, nil
}

func (d *db) names(p string) ([]string, error) {
	entries, e := storage.List(d.root, d.dir()+"/"+p)
	if e != nil {
		return nil, e
	}
	var names []string
	for _, de := range entries {
		if !storage.Ignore(de.Name()) {
			names = append(names, de.Name())
		}
	}
	return names, nil
}

// replaceable reports whether later versions take the place of a file. All other
// results are published once.
func replaceable(p string) bool { return p == "materials.json" || path.Dir(p) == "revisions" }

// Session files are published once and never replaced.
var sessionFiles = []string{"sessions/*/*.json", "sessions/*/corrections/*.json"}

// kept confirms that the last journaled body of every matching path is still on
// disk. A file that was published and is now absent is a gap in the history,
// not something that never happened.
func (d *db) kept(patterns ...string) error {
	names, e := d.names("requests")
	if e != nil {
		return e
	}
	published := map[string][]string{}
	replaced := map[[2]string]bool{}
	for _, name := range names {
		var x intent
		if _, e = d.read("requests/"+name, &x); e != nil || !storage.Path(x.Path) {
			return reject(Invalid, "requests")
		}
		if slices.ContainsFunc(patterns, func(v string) bool { ok, _ := path.Match(v, x.Path); return ok }) {
			published[x.Path] = append(published[x.Path], estmodel.SHA(x.Body))
			replaced[[2]string{x.Path, x.Before}] = true
		}
	}
	for p, digests := range published {
		b, e := storage.Read(d.root, d.dir()+"/"+p)
		if errors.Is(e, fs.ErrNotExist) {
			return reject(EvidenceMissing, p)
		}
		if e != nil {
			return e
		}
		now := estmodel.SHA(b)
		if !slices.Contains(digests, now) || replaced[[2]string{p, now}] {
			return reject(WrongDigest, p)
		}
	}
	return nil
}

func version(p string, n int) string { return fmt.Sprintf("%s/v%d.json", p, n) }
func (d *db) versions(p string) (int, error) {
	names, e := d.names(p)
	if e != nil {
		return 0, e
	}
	for i := range names {
		if !slices.Contains(names, fmt.Sprintf("v%d.json", i+1)) {
			return 0, reject(Invalid, "version")
		}
	}
	return len(names), nil
}

func (d *db) starts() (map[string]Start, Lock, error) {
	// The end or a correction also proves that a session was started.
	if e := d.kept(sessionFiles...); e != nil {
		return nil, Lock{}, e
	}
	names, e := d.names("sessions")
	if e != nil {
		return nil, Lock{}, e
	}
	starts := map[string]Start{}
	var locked Lock
	seen := map[int]bool{}
	for _, id := range names {
		var x Start
		_, e := d.read("sessions/"+id+"/start.json", &x)
		if errors.Is(e, fs.ErrNotExist) {
			// An interrupted start leaves at most an empty directory.
			rest, e := d.names("sessions/" + id)
			if e != nil {
				return nil, Lock{}, e
			}
			if len(rest) > 0 {
				return nil, Lock{}, reject(EvidenceMissing, "sessions/"+id+"/start.json")
			}
			continue
		}
		if e != nil || x.Seq <= 0 || seen[x.Seq] {
			return nil, Lock{}, reject(Invalid, "seq")
		}
		seen[x.Seq] = true
		starts[id] = x
		if x.Seq == 1 {
			locked = x.CriteriaLock
		}
	}
	if len(starts) > 0 {
		var cr Criteria
		b, e := d.read(version("criteria", locked.Version), &cr)
		if e != nil || cr.AfterStart || locked.SHA256 != estmodel.SHA(b) {
			return nil, Lock{}, reject(Unlocked, "criteria")
		}
		for _, x := range starts {
			if x.Seq > len(starts) || x.CriteriaLock != locked {
				return nil, Lock{}, reject(Unlocked, "criteria")
			}
		}
	}
	return starts, locked, nil
}

func (s Store) Criteria(req string, base int, v Criteria) (*Criteria, error) {
	return write(s, req, "criteria", base, v, func(d *db, x *Criteria) (string, error) {
		n, e := d.versions("criteria")
		if e != nil {
			return "", e
		}
		if n != base {
			return "", reject(Conflict, "base_version")
		}
		starts, _, e := d.starts()
		if e != nil {
			return "", e
		}
		x.AfterStart = len(starts) > 0
		x.Schema = "ariadne.trial-criteria/v1"
		x.At = s.now()
		if len(x.Criteria) == 0 {
			x.Criteria = []Criterion{{"independent", "可復用舊腳本，次日憑樹和斷點獨立接續、糾錯、解釋結果，不用外部筆記或提醒", "external_reminders", 0}}
		}
		seen := map[string]bool{}
		for _, c := range x.Criteria {
			if !storage.ID(c.ID) || seen[c.ID] || c.Measure == "" || c.Text == "" || c.Threshold == nil || x.ChosenBy == "" {
				return "", reject(Invalid, "criteria")
			}
			if _, e := c.exceeded(&End{}); e != nil {
				return "", e
			}
			seen[c.ID] = true
		}
		return version("criteria", n+1), nil
	})
}

func (s Store) Materials(req string, base int, v Materials) (*Materials, error) {
	return write(s, req, "materials", base, v, func(d *db, x *Materials) (string, error) {
		var old Materials
		if _, e := d.read("materials.json", &old); e != nil && !errors.Is(e, fs.ErrNotExist) {
			return "", e
		}
		if old.Version != base {
			return "", reject(Conflict, "base_version")
		}
		seen := map[string]bool{}
		for _, m := range x.Materials {
			if !storage.ID(m.ID) || m.Equiv == "" || seen[m.ID] {
				return "", reject(Invalid, "material")
			}
			seen[m.ID] = true
		}
		x.Version = base + 1
		return "materials.json", nil
	})
}

func (s Store) Start(req, id string, v Start) (*Start, error) {
	return write(s, req, "start/"+id, 0, v, func(d *db, x *Start) (string, error) {
		if !storage.NewID(id) || !storage.NewID(x.Participant.Code) || !slices.Contains([]string{"future_self", "peer", "assistant"}, x.Participant.Role) || required[x.Task] == nil || !slices.Contains([]string{"new", "old"}, x.Tool) || x.Material == "" || x.Equiv == "" {
			return "", reject(Invalid, "start")
		}
		if a := x.Assignment; a != nil && (x.Task != Rescue || !storage.ID(a.BaseRun) || a.Record == "") {
			return "", reject(Invalid, "assignment")
		}
		if x.StartedAt == "" {
			x.StartedAt = s.now()
		}
		if !validTime(x.StartedAt) {
			return "", reject(Invalid, "started_at")
		}
		starts, lock, e := d.starts()
		if e != nil {
			return "", e
		}
		x.Seq = len(starts) + 1
		if x.Seq == 1 {
			n, e := d.versions("criteria")
			if e != nil {
				return "", e
			}
			var c Criteria
			b, e := d.read(version("criteria", n), &c)
			if n == 0 || e != nil || c.AfterStart {
				return "", reject(Unlocked, "criteria")
			}
			lock = Lock{n, estmodel.SHA(b)}
		}
		x.CriteriaLock = lock
		return "sessions/" + id + "/start.json", nil
	})
}

func validSegments(v []Segment) bool {
	for _, x := range v {
		if x.Minutes < 0 || !slices.Contains([]string{"hands_on", "waiting", "checking", "wrong_edit", "rework", "help"}, x.Kind) {
			return false
		}
	}
	return true
}

func (d *db) validateEnd(id string, x *End) error {
	if !storage.NewID(id) || !validTime(x.EndedAt) || !validSegments(x.Segments) || x.ExternalReminders < 0 || x.HelpRequests < 0 || x.ErrorsFound < 0 {
		return reject(Invalid, "end")
	}
	var a Start
	if _, e := d.read("sessions/"+id+"/start.json", &a); e != nil {
		return reject(EvidenceMissing, "start")
	}
	checked := map[Ref]bool{}
	for code, ch := range x.Checks {
		kinds, ok := required[a.Task][code]
		if !ok {
			return reject(Invalid, "checks")
		}
		for _, ref := range ch.Evidence {
			if !slices.Contains(kinds, ref.Kind) {
				return reject(WrongKind, string(code))
			}
			if checked[ref] {
				continue
			}
			if _, e := d.verify(id, a, x, ref); e != nil {
				var bad *Error
				if !errors.As(e, &bad) || bad.Code != ReplayUnavailable {
					return e
				}
			}
			checked[ref] = true
		}
	}
	return nil
}

func (s Store) End(req, id string, v End) (*End, error) {
	return write(s, req, "end/"+id, 0, v, func(d *db, x *End) (string, error) { return "sessions/" + id + "/end.json", d.validateEnd(id, x) })
}

func (s Store) Correct(req, id string, base int, v Correction) (*Correction, error) {
	return write(s, req, "correct/"+id, base, v, func(d *db, x *Correction) (string, error) {
		if !storage.NewID(id) || !validSegments(x.Segments) || x.Reason == "" || x.Segments == nil && x.End == nil {
			return "", reject(Invalid, "correction")
		}
		var end End
		dir := "sessions/" + id
		if _, e := d.read(dir+"/end.json", &end); e != nil {
			return "", reject(EvidenceMissing, "end")
		}
		if x.End != nil {
			if e := d.validateEnd(id, x.End); e != nil {
				return "", e
			}
		}
		n, e := d.versions(dir + "/corrections")
		if e != nil {
			return "", e
		}
		if base != n {
			return "", reject(Conflict, "base_version")
		}
		x.At = s.now()
		return version(dir+"/corrections", n+1), nil
	})
}

func (s Store) Adoption(req, id string, v Adoption) (*Adoption, error) {
	return write(s, req, "adoption/"+id, 0, v, func(d *db, x *Adoption) (string, error) {
		if !storage.NewID(id) {
			return "", reject(Invalid, "id")
		}
		for _, a := range []Stage{x.Demo, x.Question, x.Reuse, x.Proposal, x.Budget, x.Payment} {
			if a.Payer != nil && !slices.Contains([]string{"student", "group", "school"}, *a.Payer) || a.Observed != nil && (a.At == nil || !validTime(*a.At)) {
				return "", reject(Invalid, "adoption")
			}
		}
		x.Schema = "ariadne.trial-adoption/v1"
		return "adoption/" + id + ".json", nil
	})
}
