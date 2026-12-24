// Package access decides whether material may still be used. The researcher can
// withdraw the permission for a source, a batch, a run or a file. From then on
// nothing that rests on it is given out, and what is stored of it can be erased
// file by file.
//
// Whatever cannot be read, cannot be written or is not wired in is a refusal. It
// is never taken to mean that nothing was withdrawn.
package access

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	// ErrRevoked is what every refusal of a withdrawn material matches.
	ErrRevoked = errors.New("原文已撤权")
	ErrUnknown = errors.New("无法确认使用许可，已拒绝")
	ErrUnwired = errors.New("没有接上许可核对所需的来源")
	ErrStudy   = errors.New("研究身份不一致")
	ErrExpired = errors.New("许可已到期，请登记新的许可")
	ErrSettled = errors.New("所指的一笔不是未结清的撤权")
	ErrStale   = errors.New("删除清单已改变，请重新查看")
	ErrChoice  = errors.New("所选项目不可删除")
	// ErrErased refuses to build on a run of which files were erased.
	ErrErased = errors.New("运行内容已依撤权删除")
)

// Use is what somebody wants to do with a material.
type Use string

const (
	Original Use = "original"
	Fragment Use = "fragment"
	Derived  Use = "derived"
	Citation Use = "citation"
	Rerun    Use = "rerun" // also to trust a run, to derive from it and to compare it
	Copy     Use = "copy"
)

var uses = []Use{Original, Fragment, Derived, Citation, Rerun, Copy}

// Keep says what of a material may stay once its permission has ended.
type Keep struct {
	Original bool `json:"keep_original"`
	Derived  bool `json:"keep_derived"`
	Citation bool `json:"keep_citation"`
}

func (k Keep) allows(u Use) bool {
	return u == Derived && k.Derived || u == Citation && k.Citation
}

// Store is the record of permissions of a workspace. The caller holds
// dispatch.lock for every method whose name ends in Locked. The others take no
// lock of the workspace or of a study, so they can be called under any.
type Store struct {
	Work *os.Root // the workspace
	Runs *os.Root // the archived runs
	Now  func() time.Time

	Origins Origins
	// Sources are asked who refers to a file. All that Needed names must be there,
	// or nothing can be erased.
	Sources map[string]Source
	Jobs    Jobs
	Archive Archive
	// Hold runs fn with the locks of all studies whose material a source reads,
	// after dispatch.lock.
	Hold func(fn func() error) error

	fault func(string) // of tests, after each step that changes the disk
}

// wired refuses before anything is written.
func (s *Store) wired(needs ...bool) error {
	if s.Work == nil || slices.Contains(needs, false) {
		return ErrUnwired
	}
	return nil
}

func (s *Store) step(at string) {
	if s.fault != nil {
		s.fault(at)
	}
}

func (s *Store) clock() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

const (
	kindSource  = "source"
	kindBatch   = "batch"
	kindRun     = "run"
	kindFile    = "file"
	kindDataset = "dataset"
	kindCapture = "capture"
)

// File names content by its digest, wherever it is stored.
func File(study refs.Study, sha256 string) refs.Ref {
	return refs.Ref{Study: study, Kind: kindFile, SHA256: sha256}
}

// Subject is what a permission is about: a source, a batch or a run as a whole,
// or every file with one content.
type Subject struct {
	Kind   string    `json:"kind"`
	Ref    *refs.Ref `json:"ref,omitempty"`
	SHA256 string    `json:"sha256,omitempty"`
}

func (x Subject) check(study refs.Study) error {
	switch x.Kind {
	case kindFile:
		if x.Ref == nil && digest(x.SHA256) {
			return nil
		}
	case kindSource, kindBatch, kindRun:
		if x.SHA256 == "" && x.Ref != nil && x.Ref.Kind == x.Kind && x.Ref.Study == study && fs.ID(x.Ref.ID) {
			return nil
		}
	}
	return fmt.Errorf("%w：subject", refs.ErrInvalid)
}

func (x Subject) ref(study refs.Study) refs.Ref {
	if x.Ref != nil {
		return *x.Ref
	}
	return File(study, x.SHA256)
}

// mark names a subject whatever its version is. A new version of a source has
// the same original.
type mark struct {
	study    refs.Study
	kind, id string
}

func markOf(r refs.Ref) mark {
	if r.Kind == kindFile {
		return mark{r.Study, r.Kind, r.SHA256}
	}
	return mark{r.Study, r.Kind, r.ID}
}

func digest(s string) bool {
	return len(s) == 64 && !slices.ContainsFunc([]byte(s), func(c byte) bool { return (c < '0' || c > '9') && (c < 'a' || c > 'f') })
}

// End says that the permission for a subject is over. Seq is its line in the log,
// or zero while an expiry is not written down yet.
type End struct {
	Seq     int        `json:"seq"`
	Study   refs.Study `json:"study"`
	Subject Subject    `json:"subject"`
	At      time.Time  `json:"at"`
	Reason  string     `json:"reason"`
	Keep
	// License is the last permission, if there was one.
	License *Licensed `json:"license"`
}

// Licensed is a permission as a plan rests on it.
type Licensed struct {
	Seq int `json:"seq"`
	Keep
	ExpiresAt   *time.Time `json:"expires_at"`
	BasisSHA256 string     `json:"basis_sha256"`
}

func (e End) is(o End) bool {
	return e.Seq == o.Seq && e.Study == o.Study && markOf(e.ref()) == markOf(o.ref())
}

func (e End) ref() refs.Ref { return e.Subject.ref(e.Study) }

// of says whether the end is about content as such, and about this one.
func (e End) of(sha256 string) bool {
	return e.Subject.Kind == kindFile && e.Subject.SHA256 == sha256
}

// Revoked refuses a use. It names nothing of what was withdrawn.
type Revoked struct {
	At      time.Time `json:"at"`
	Reason  string    `json:"reason"`
	Allowed []Use     `json:"allowed"`
}

func (e *Revoked) Error() string {
	why := "撤权"
	if e.Reason == expired {
		why = "许可到期"
	}
	return fmt.Sprintf("%v（%s，%s）", ErrRevoked, e.At.Format(time.RFC3339), why)
}
func (e *Revoked) Is(target error) bool { return target == ErrRevoked }

// refusal is nil if every one of the ends leaves room for the use.
func refusal(ends []End, use Use) error {
	if !slices.ContainsFunc(ends, func(e End) bool { return !e.allows(use) }) {
		return nil
	}
	first := slices.MinFunc(ends, func(a, b End) int { return a.At.Compare(b.At) })
	out := &Revoked{At: first.At, Reason: first.Reason, Allowed: []Use{}}
	for _, u := range uses {
		if !slices.ContainsFunc(ends, func(e End) bool { return !e.allows(u) }) {
			out.Allowed = append(out.Allowed, u)
		}
	}
	return out
}

// unsure keeps the reason out of its text, because a package that was asked can
// name what was withdrawn in its error.
type unsure struct {
	what string
	why  error
}

func (e *unsure) Error() string   { return fmt.Sprintf("%v：%s", ErrUnknown, e.what) }
func (e *unsure) Unwrap() []error { return []error{ErrUnknown, e.why} }

func unknown(what string, e error) error { return &unsure{what, e} }
