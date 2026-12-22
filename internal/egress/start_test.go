package egress

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Start returns only after the transport took the request over, and before the
// answer. Whoever holds a lock around it has ordered the request.
func TestStart(t *testing.T) {
	t.Parallel()
	answer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-answer }))
	defer srv.Close()
	var results []func() (int, error)
	for i := range 50 {
		var taken atomic.Bool
		// The transport asks for the proxy just before the connection.
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: func(*http.Request) (*url.URL, error) { taken.Store(true); return nil, nil }}}
		results = append(results, Start(t.Context(), func(ctx context.Context) (int, error) {
			time.Sleep(time.Millisecond)
			req, e := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
			if e != nil {
				return 0, e
			}
			resp, e := client.Do(req)
			if e != nil {
				return 0, e
			}
			return i, resp.Body.Close()
		}))
		if !taken.Load() {
			t.Fatal("returned before the request started")
		}
	}
	close(answer)
	for i, result := range results {
		if n, e := result(); e != nil || n != i {
			t.Fatal(n, e)
		}
	}
	// An exchange that ends on its own way never blocks anyone, and never counts
	// as an answer.
	root, e := os.OpenRoot(t.TempDir())
	must(t, e)
	defer root.Close()
	s := &jobs.Store{Root: root}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	get := func(ctx context.Context) error {
		req, e := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		must(t, e)
		resp, e := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
		if e == nil {
			e = resp.Body.Close()
		}
		return e
	}
	for name, x := range map[string]struct {
		ctx      context.Context
		exchange func(context.Context) (int, error)
		want     error
	}{
		"before the network": {t.Context(), func(context.Context) (int, error) { runtime.Goexit(); return 1, nil }, errUnfinished},
		"after the start":    {t.Context(), func(ctx context.Context) (int, error) { get(ctx); runtime.Goexit(); return 1, nil }, errUnfinished},
		"cancelled":          {stopped, func(ctx context.Context) (int, error) { return 1, get(ctx) }, context.Canceled},
	} {
		done := make(chan error, 1)
		go func() {
			var result func() (int, error)
			if e := s.Locked(func() error { result = Start(x.ctx, x.exchange); return nil }); e != nil {
				done <- e
				return
			}
			_, e := result()
			done <- errors.Join(e, s.Locked(func() error { return nil }))
		}()
		select {
		case e := <-done:
			if !errors.Is(e, x.want) {
				t.Error(name, e)
			}
		case <-time.After(20 * time.Second):
			t.Fatal(name, "still waiting")
		}
	}
	// An exchange that never reaches the network ends the wait as well.
	broken := errors.New("broken")
	if _, e := Start(t.Context(), func(context.Context) (int, error) { return 0, broken })(); !errors.Is(e, broken) {
		t.Fatal(e)
	}
}
