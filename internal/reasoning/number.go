package reasoning

import (
	"math/big"
	"regexp"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Number is a number as somebody wrote it. It is compared exactly, so nothing is
// rounded onto a limit.
type Number string

var decimal = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE]([+-]?[0-9]+))?$`)

// exact reads a decimal. One with more digits or a larger exponent than any float
// needs is refused, since to calculate with it could take for ever.
func exact(s string) (*big.Rat, bool) {
	const most = 1000
	parts := decimal.FindStringSubmatch(s)
	if len(s) > most || parts == nil {
		return nil, false
	}
	if parts[4] != "" {
		if n, err := strconv.Atoi(parts[4]); err != nil || max(n, -n) > most {
			return nil, false
		}
	}
	return new(big.Rat).SetString(s)
}

// compare orders two numbers. Without two of them there is no order.
func compare(a, b Number) (int, bool) {
	x, ok := exact(string(a))
	y, also := exact(string(b))
	if !ok || !also {
		return 0, false
	}
	return x.Cmp(y), true
}

func less(a, b Number) bool { c, ok := compare(a, b); return ok && c < 0 }
func same(a, b Number) bool { c, ok := compare(a, b); return ok && c == 0 }

// UnmarshalJSON refuses a number in quotes, which json.Number would take.
func (n *Number) UnmarshalJSON(b []byte) error {
	if _, ok := exact(string(b)); !ok {
		return refs.ErrInvalid
	}
	*n = Number(b)
	return nil
}

func (n Number) MarshalJSON() ([]byte, error) {
	if _, ok := exact(string(n)); !ok {
		return nil, refs.ErrInvalid
	}
	return []byte(n), nil
}
