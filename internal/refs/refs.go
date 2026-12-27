// Package refs names stored objects by version and digest, and writes changes
// that touch several files as one operation.
package refs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

var (
	ErrNotFound = errors.New("找不到所引对象")
	ErrDigest   = errors.New("所引版本的摘要不符")
	ErrStudy    = errors.New("引用不属于本研究")
	ErrKind     = errors.New("没有登记的引用种类")
	ErrInvalid  = errors.New("无效的字段或编号")
	ErrConflict = errors.New("同一请求编号已有不同内容")
	ErrDecision = errors.New("所替代的决定不是最新的决定")
	ErrIdentity = errors.New("只有研究者可以执行这一操作")
	ErrDamaged  = fs.Damaged
)

// Stale refuses a write that was not based on the latest version.
type Stale struct {
	Latest Object `json:"latest"`
}

func (*Stale) Error() string { return "对象已有新版本" }

// Study identifies a study. A synthetic and a real one may share an id.
type Study struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
}

// UnmarshalJSON refuses a study that does not say its kind. Read as false, that
// would be the real study.
func (s *Study) UnmarshalJSON(raw []byte) error {
	var x struct {
		ID        string `json:"id"`
		Synthetic *bool  `json:"synthetic"`
	}
	if e := fs.Decode(raw, &x); e != nil {
		return e
	}
	if x.Synthetic == nil {
		return fmt.Errorf("%w：研究 %s 没有写明是真实还是合成（synthetic）", fs.Damaged, x.ID)
	}
	*s = Study{x.ID, *x.Synthetic}
	return nil
}

// Dir is the name of the study in every path.
func (s Study) Dir() string { return fs.StudyName(s.ID, s.Synthetic) }
func (s Study) valid() bool { return fs.ID(s.ID) }

// Compare orders studies by the bytes of their ids, and of one id the real study
// comes first. Locks are taken in this order, so there is no other one.
func (s Study) Compare(t Study) int {
	if c := strings.Compare(s.ID, t.ID); c != 0 || s.Synthetic == t.Synthetic {
		return c
	}
	if t.Synthetic {
		return -1
	}
	return 1
}

func parseStudy(dir string) (Study, bool) {
	id, synthetic, ok := fs.ParseStudy(dir)
	return Study{ID: id, Synthetic: synthetic}, ok
}

// Ref names one version of one object. Version is zero for a kind that never
// changes.
type Ref struct {
	Study   Study  `json:"study"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}

// Whole says whether a stored reference names one version of an object. It does not
// say that the version is there.
func (r Ref) Whole() bool {
	p, ok := placeOf(r.Kind)
	version := r.Version >= 0
	if ok {
		version = version && (r.Version > 0) == (p.shape == versioned || p.shape == lines && !p.sole)
	}
	return r.Study.valid() && r.Kind != "" && r.ID != "" && digest.MatchString(r.SHA256) && version
}

// Object is what a reference resolves to.
type Object struct {
	Ref     Ref             `json:"ref"`
	Content json.RawMessage `json:"content"`
}

type Resolver interface {
	Resolve(Ref) (Object, error)
}

// Registry dispatches by kind. An unregistered kind is not a missing object.
type Registry map[string]Resolver

func (g Registry) Resolve(r Ref) (Object, error) {
	x := g[r.Kind]
	if x == nil {
		return Object{}, ErrKind
	}
	return x.Resolve(r)
}

// Actor is who asked for a write. Only the core makes one, from the identity
// of the call, so its zero value names nobody.
type Actor struct {
	researcher bool
	job, seat  string
}

func Researcher() Actor                  { return Actor{researcher: true} }
func Assistant(job, seat string) Actor   { return Actor{job: job, seat: seat} }
func (a Actor) IsResearcher() bool       { return a.researcher }
func (a Actor) Seat() (job, seat string) { return a.job, a.seat }
func (a Actor) valid() bool {
	return a.researcher && a.job == "" && a.seat == "" || !a.researcher && fs.ID(a.job) && fs.ID(a.seat)
}

type seat struct {
	Job  string `json:"job"`
	Seat string `json:"seat"`
}

func (a Actor) MarshalJSON() ([]byte, error) {
	if !a.valid() {
		return nil, ErrIdentity
	}
	if a.researcher {
		return []byte(`"researcher"`), nil
	}
	return json.Marshal(seat{a.job, a.seat})
}
func (a *Actor) UnmarshalJSON(b []byte) error {
	var s seat
	if string(b) == `"researcher"` {
		*a = Researcher()
	} else if fs.Decode(b, &s) != nil {
		return ErrInvalid
	} else {
		*a = Assistant(s.Job, s.Seat)
	}
	if !a.valid() {
		return ErrInvalid
	}
	return nil
}

// Canonical is the JSON text with sorted member names that digests cover.
func Canonical(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var x any
	if d.Decode(&x) != nil {
		return nil, ErrInvalid
	}
	return json.Marshal(x)
}

// Digest is the SHA-256 of the canonical JSON.
func Digest(v any) (string, error) {
	b, err := Canonical(v)
	return fs.Hash(b), err
}

// Read decodes the content of an object. Unknown members mean damage.
func Read[T any](o Object) (T, error) {
	var x, none T
	if err := fs.Decode(o.Content, &x); err != nil {
		return none, err
	}
	return x, nil
}

// Exact decodes what the core stored, and refuses what it would have written in
// another way: a member that is gone or null, or an empty one that is left out
// otherwise. A member that is added to a type later has to be marked as omitempty.
func Exact[T any](raw []byte) (T, error) {
	var x, none T
	if fs.Decode(raw, &x) != nil {
		return none, ErrDamaged
	}
	again, err := json.Marshal(x)
	if err != nil {
		return none, ErrDamaged
	}
	if bytes.Equal(again, raw) {
		return x, nil
	}
	// A log holds the canonical text, which has another order of the members.
	was, bad := Canonical(json.RawMessage(raw))
	if now, err := Canonical(json.RawMessage(again)); err != nil || bad != nil || !bytes.Equal(was, now) {
		return none, ErrDamaged
	}
	return x, nil
}

// FieldError lists members that a request must not carry.
type FieldError struct {
	Fields []string `json:"fields"`
}

func (e *FieldError) Error() string {
	return "请求带有只能由核心写入的字段：" + strings.Join(e.Fields, "、")
}
func (e *FieldError) Is(target error) bool { return target == ErrInvalid }

// core are the members that the core writes, whoever asks for something.
var core = []string{"by", "proposed_by", "decided_by", "pass", "sufficient", "set_at", "set_seq", "seen"}

// coreOnly also covers a reference to a decision, and a member that anybody may
// have as long as it does not hold a judgment.
func coreOnly(name string, value any) bool {
	switch name {
	case "kind":
		return value == decisionKind || value == "decision"
	case "state", "verdict", "discriminant", "order_evidence":
		return value == "pass" || value == "fail" || value == "sufficient" || value == "insufficient"
	}
	return slices.Contains(core, name)
}

// Reserved finds the members that only the core writes, at any depth, and names
// them by path. More, if there is one, adds others to them.
func Reserved(raw []byte, more func(name string, value any) bool) error {
	var x any
	if !fs.UniqueJSON(raw) || json.Unmarshal(raw, &x) != nil {
		return ErrInvalid
	}
	var found []string
	var walk func(string, any)
	walk = func(at string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(v)) {
				if name := strings.ToLower(k); coreOnly(name, v[k]) || more != nil && more(name, v[k]) {
					found = append(found, at+k)
				} else {
					walk(at+k+".", v[k])
				}
			}
		case []any:
			for _, x := range v {
				walk(at, x)
			}
		}
	}
	walk("", x)
	if len(found) > 0 {
		return &FieldError{Fields: found}
	}
	return nil
}

// Parse decodes a request. It refuses what only the core writes, and any member
// that the operation does not know.
func Parse(raw []byte, out any) error {
	if err := Reserved(raw, nil); err != nil {
		return err
	}
	if fs.Decode(raw, out) != nil {
		return ErrInvalid
	}
	return nil
}

var (
	// Lower case only: the usual macOS volumes do not tell two spellings apart.
	objectID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,199}$`)
	digest   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)
