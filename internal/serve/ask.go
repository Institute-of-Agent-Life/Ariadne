package serve

import (
	"bytes"
	"context"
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
	for _, x := range slices.Concat(libraryRoutes, modelRoutes) {
		if id, ok := match(x.path, parts); ok && x.method == method {
			return x.run(&visit{&desk{bench: b}, r, path, id, body})
		}
	}
	return nil, lineage.ErrNotFound
}
