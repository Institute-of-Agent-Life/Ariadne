// Package manuscript keeps the papers of a study: their text, the claims in it,
// and what every sentence and every number rests on. When evidence falls away it
// says which words have to be narrowed. It never rewrites the text itself.
package manuscript

import (
	"fmt"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

func refuse(reasons ...string) error { return &library.Refused{Reasons: reasons} }

// list keeps an empty list apart from a missing one in the stored JSON.
func list[T any](x []T) []T {
	if x == nil {
		return []T{}
	}
	return x
}

func invalid(field string) error { return fmt.Errorf("%w：%s", refs.ErrInvalid, field) }
