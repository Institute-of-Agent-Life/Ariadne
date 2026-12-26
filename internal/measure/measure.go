// Package measure turns judged comments into numbers. A measurement is a fixed
// combination of versions, so it gives the same number for ever, and what makes
// two of them differ can be told apart. What nobody judged, what nobody could
// tell and what is missing are never counted as a no.
package measure

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/rawdata"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/ruleset"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Store reads and writes the measurements of a study. Only the researcher writes
// here.
type Store struct {
	Journal *refs.Journal
	Raw     *rawdata.Store
	Coding  *coding.Store
	Rules   *ruleset.Store
	Causal  *causal.Store
	Runs    Runs
}

// Labels, identities and measurements share the lock of the library, so what a
// snapshot takes from the log of a dataset is of one moment.
var locks = []refs.Lock{refs.Library}

func refuse(reasons ...string) error      { return &library.Refused{Reasons: reasons} }
func invalid(field string) error          { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }
func blank(s string) bool                 { return strings.TrimSpace(s) == "" }
func one[T comparable](x T, of ...T) bool { return slices.Contains(of, x) }
func isMissing(err error) bool            { return errors.Is(err, refs.ErrNotFound) }

// list keeps an empty list apart from a missing one in the stored JSON.
func list[T any](x []T) []T {
	if x == nil {
		return []T{}
	}
	return x
}

func name(h library.Head, kind string) string {
	if h.ID != "" || h.BaseVersion != 0 {
		return h.ID
	}
	return kind + "-" + fs.Hash([]byte(h.RequestID))[:16]
}

// Reader is the measurements of a study with its coding, while the lock is held.
type Reader struct {
	*coding.Reader
	store *Store
}

// Read runs fn on the published measurements of a study. It can run fn again, so
// fn starts anew each time.
func (s *Store) Read(study refs.Study, fn func(*Reader) error) error {
	return s.Coding.Read(study, func(r *coding.Reader) error { return fn(&Reader{r, s}) })
}

func (s *Store) request(study refs.Study, by refs.Actor, id, op string, body any) refs.Request {
	return refs.Request{Study: study, ID: id, Op: op, Body: body, By: by, Locks: locks}
}

// write runs a change that only the researcher may make.
func (s *Store) write(study refs.Study, by refs.Actor, id, op string, body any, plan func(*Reader, *refs.Tx) error) (out refs.Result, err error) {
	if !by.IsResearcher() {
		return out, refs.ErrIdentity
	}
	err = s.Coding.Retry(func() error {
		out, err = s.Journal.Write(s.request(study, by, id, op, body), func(tx *refs.Tx) error {
			return plan(&Reader{s.Coding.At(&tx.View, id), s}, tx)
		})
		return err
	})
	return out, err
}

// put stores the next version of an object.
func (s *Store) put(study refs.Study, by refs.Actor, h library.Head, kind string, body any, content func(*Reader, *refs.Tx) (any, error)) (refs.Object, error) {
	res, err := s.write(study, by, h.RequestID, kind, body, func(r *Reader, tx *refs.Tx) error {
		if err := r.intact(kind, name(h, kind)); err != nil {
			return err
		}
		x, err := content(r, tx)
		if err != nil {
			return err
		}
		o, err := tx.Put(kind, name(h, kind), h.BaseVersion, x)
		if err != nil {
			return err
		}
		return add(tx, "measure_log", refs.Sole, func(seq int) any { return Listed{seq, o.Ref} })
	})
	if err != nil {
		return refs.Object{}, err
	}
	return sole(res, kind)
}

// sole is what a request has stored. One of the same id could have stored something
// else, or nothing.
func sole(done refs.Result, kind string) (refs.Object, error) {
	if len(done.Outputs) == 0 || done.Outputs[0].Ref.Kind != kind {
		return refs.Object{}, refs.ErrDamaged
	}
	return done.Outputs[0], nil
}

func load[T any](r refs.Resolver, kind string, ref refs.Ref) (T, error) {
	var none T
	if ref.Kind != kind {
		return none, refs.ErrKind
	}
	o, err := r.Resolve(ref)
	if err != nil {
		return none, err
	}
	return refs.Read[T](o)
}

// keep stores bytes under their digest. What is there already stays, so it has to be
// the same: nothing new may name a damaged file.
func (s *Store) keep(study refs.Study, b []byte) (string, error) {
	sha := fs.Hash(b)
	if err := s.Journal.Keep(study, "measures/"+sha, b); err != nil {
		return "", err
	}
	_, err := s.kept(study, sha)
	return sha, err
}

// hash is the digest of some bytes, which names them.
func hash(b []byte) string { return fs.Hash(b) }

// kept reads what a stored version names. That it is gone is damage.
func (s *Store) kept(study refs.Study, sha string) ([]byte, error) {
	b, err := s.Journal.Kept(study, "measures/"+sha)
	if isMissing(err) || err == nil && fs.Hash(b) != sha {
		err = refs.ErrDamaged
	}
	return b, err
}

// A number that somebody gives is exact: 0.1 is a tenth.
func number(n json.Number) (*big.Rat, bool) {
	s := n.String()
	if len(s) > 40 || strings.ContainsAny(s, "/xXpP_eE") {
		return nil, false
	}
	x, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, false
	}
	long, _ := x.FloatPrec()
	return x, long <= decimals
}

// decimals is how many decimals a float still tells apart.
const decimals = 15

// decimal is a number as a table has it.
func decimal(x *big.Rat) string {
	if x.IsInt() {
		return x.Num().String()
	}
	if n, exact := x.FloatPrec(); exact && n <= decimals {
		return x.FloatString(n)
	}
	f, _ := x.Float64()
	return strconv.FormatFloat(f, 'g', -1, 64)
}
