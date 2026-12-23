// Package inventory registers what an existing project directory holds, copies
// old regression tables cell by cell, and says which of their numbers a trusted
// run gives as well. It only ever reads the directory, and a number that agrees
// is never called reproduced on that ground alone.
package inventory

import (
	"errors"
	"fmt"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrDir     = errors.New("无法读取这个目录")
	ErrHidden  = errors.New("不读取 secrets、.git 与以点开头的项目")
	ErrLink    = errors.New("不跟随符号链接")
	ErrSpecial = errors.New("只读取普通文件")
	ErrInside  = errors.New("这个目录与工作区重叠，登记会写入该目录")
	ErrStore   = errors.New("无法确认工作区现在的位置，没有读取")
	ErrMissing = errors.New("目录中没有这个文件")
	ErrMoving  = errors.New("读取期间文件被改动，请重试")
	// ErrUnwired refuses to read while nobody can say whether reading is allowed.
	ErrUnwired = errors.New("没有接上读取许可的核对")
)

// Limit refuses what is too large as a whole. No part of it is registered.
type Limit struct {
	What string `json:"what"`
	Path string `json:"path"` // inside the directory
}

func (e *Limit) Error() string {
	if e.Path == "" {
		return "超出上限：" + e.What
	}
	return "超出上限：" + e.What + "（" + e.Path + "）"
}

// Store reads directories and archived runs, and keeps what they show.
type Store struct {
	Journal *refs.Journal
	Runs    string // the archived runs
	Trust   Trust
	Access  Access

	limits *limits      // of tests, instead of the standard ones
	pause  func(string) // of tests, between two readings of the same thing
}

// Trust says which runs may serve as evidence in a study.
type Trust interface {
	// Check refuses a run that is not of the study, was changed or was withdrawn.
	Check(study refs.Study, run, sha256 string) error
	// Trusted lists the runs that Check accepts.
	Trusted(study refs.Study) ([]refs.Ref, error)
}

// Target is content that is about to be read or has been read. Path is inside
// the directory, or inside the run if there is one.
type Target struct {
	Run    string `json:"run,omitempty"`
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// Access refuses content whose permission has ended. It is asked again under
// the lock of the study, just before anything of that content is published.
type Access interface {
	Check(study refs.Study, use string, targets []Target) error
}

const (
	useInventory = "inventory"
	useTable     = "oldtable"
	useScripts   = "script_status"
)

func (s *Store) allowed(study refs.Study, use string, targets ...Target) error {
	if s.Access == nil {
		return ErrUnwired
	}
	return s.Access.Check(study, use, targets)
}

var useOf = map[string]string{"inventory": useInventory, "oldtable": useTable, "script_map": useScripts}

// covered is stored content that says what it was taken from.
type covered interface {
	covers() (use string, targets []Target)
}

// cleared asks for all that a stored content was taken from whether it may be
// used now. Nothing is written or given out without it, whether the content is
// new or was written long ago.
func (s *Store) cleared(study refs.Study, x covered) error {
	use, targets := x.covers()
	return s.clearedFor(study, use, targets)
}

func (s *Store) clearedFor(study refs.Study, use string, targets []Target) error {
	if err := s.allowed(study, use, targets...); err != nil {
		return err
	}
	for _, t := range targets {
		if t.Run == "" {
			continue
		}
		if err := s.trusted(study, refs.Ref{Study: study, Kind: "run", ID: t.Run, SHA256: t.SHA256}); err != nil {
			return err
		}
	}
	return nil
}

func read(o refs.Object) (covered, error) {
	switch o.Ref.Kind {
	case "inventory":
		return refs.Read[Inventory](o)
	case "oldtable":
		return refs.Read[OldTable](o)
	case "script_map":
		return refs.Read[ScriptMap](o)
	}
	return nil, refs.ErrKind
}

func ofRun(r refs.Ref) Target { return Target{Run: r.ID, SHA256: r.SHA256} }

func (s *Store) at(stage string) {
	if s.pause != nil {
		s.pause(stage)
	}
}

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }

// Head names the object that a request writes. An empty id with base version
// zero makes a new object, whose id follows from the request.
type Head struct {
	RequestID   string `json:"request_id"`
	ID          string `json:"id"`
	BaseVersion int    `json:"base_version"`
}

func (h Head) name(kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return kind + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

// put writes one version of one object. dir is the directory that the request
// reads, if any. prepare reads the disk before the lock is taken, and not at all
// for a request that was already carried out. plan makes the content from what is
// stored by then.
func (s *Store) put(study refs.Study, by refs.Actor, h Head, kind string, body any, dir string, prepare func() error, plan func(*refs.Tx) (covered, error)) (refs.Object, error) {
	if !by.IsResearcher() {
		return refs.Object{}, refs.ErrIdentity
	}
	if !fs.ID(h.RequestID) {
		return refs.Object{}, invalid("request_id")
	}
	if err := s.allowed(study, useOf[kind]); err != nil {
		return refs.Object{}, err
	}
	if err := s.apart(dir); err != nil {
		return refs.Object{}, err
	}
	if _, err := s.Journal.Status(study, h.RequestID); errors.Is(err, refs.ErrNotFound) {
		if err = prepare(); err != nil {
			return refs.Object{}, err
		}
		s.at("prepared")
		if err = s.apart(dir); err != nil { // reading can take long
			return refs.Object{}, err
		}
	} else if err != nil {
		return refs.Object{}, err
	}
	r := refs.Request{Study: study, ID: h.RequestID, Op: kind, Body: body, By: by, Locks: []refs.Lock{refs.Library}}
	fresh := false
	out, err := s.Journal.Write(r, func(tx *refs.Tx) error {
		fresh = true
		x, err := plan(tx)
		if err == nil {
			err = s.cleared(study, x)
		}
		if err == nil {
			_, err = tx.Put(kind, h.name(kind), h.BaseVersion, x)
		}
		return err
	})
	var stale *refs.Stale
	if errors.As(err, &stale) {
		return refs.Object{}, s.newer(study, stale.Latest)
	}
	if err != nil {
		return refs.Object{}, err
	}
	if !fresh {
		if err = s.readable(study, out.Outputs[0]); err != nil {
			return refs.Object{}, err
		}
	}
	return out.Outputs[0], nil
}

// newer says which version is the latest. What the journal gave is not passed on,
// because it holds the content also when that may not be read any more.
func (s *Store) newer(study refs.Study, o refs.Object) error {
	if s.readable(study, o) != nil {
		o.Content = nil
	}
	return &refs.Stale{Latest: o}
}

// readable is cleared for an object that is stored.
func (s *Store) readable(study refs.Study, o refs.Object) error {
	x, err := read(o)
	if err != nil {
		return err
	}
	return s.cleared(study, x)
}

// base reads the version that a request builds on.
func base[T any](v *refs.View, kind string, h Head) (T, error) {
	var none T
	if h.BaseVersion == 0 {
		return none, nil
	}
	o, err := v.Version(kind, h.ID, h.BaseVersion)
	if err != nil {
		return none, err
	}
	return refs.Read[T](o)
}
