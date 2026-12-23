package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// Do answers a route about a study without a core. Commands use it as the
// researcher, and so ask and are refused like the window. Uploads in parts are
// for the window only.
func (b *Bench) Do(ctx context.Context, method, path string, q url.Values, body []byte) (any, error) {
	r, e := http.NewRequestWithContext(ctx, method, "/v1/"+path+"?"+q.Encode(), bytes.NewReader(body))
	if e != nil {
		return nil, e
	}
	parts := strings.Split(path, "/")
	if strings.HasPrefix(path, "library/uploads") {
		return nil, lineage.ErrNotFound
	}
	// These are all the parts of a desk that the two tables use, but for uploads.
	d := &desk{bench: b, s: b.d.Jobs(), ending: ctx}
	for _, x := range slices.Concat(libraryRoutes, modelRoutes) {
		if id, ok := match(x.path, parts); ok && x.method == method {
			if e = Named(body); e != nil {
				return nil, e
			}
			return x.run(&visit{d, r, path, id, body})
		}
	}
	return nil, lineage.ErrNotFound
}

var errWhoseStudy = fmt.Errorf("请写明研究的编号，以及它是不是合成研究：%w", lineage.ErrBadRequest)

func named(v any) bool {
	switch v := v.(type) {
	case []any:
		return !slices.ContainsFunc(v, func(x any) bool { return !named(x) })
	case map[string]any:
		for name, x := range v {
			if study, ok := x.(map[string]any); ok && name == "study" {
				if _, ok = study["synthetic"].(bool); !ok {
					return false
				}
			}
			if !named(x) {
				return false
			}
		}
	}
	return true
}

// Named refuses a request that names a study, at any depth, without saying whether
// it is synthetic. It would be taken for the real one of the same name.
func Named(body []byte) error {
	var x any
	if len(body) == 0 || json.Unmarshal(body, &x) != nil {
		return nil // whoever reads it says what is wrong
	}
	if !named(x) {
		return errWhoseStudy
	}
	return nil
}
