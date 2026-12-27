package serve

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

// A client may open a connection before it has anything to ask. The end of the core does
// not wait for one of those.
func TestEndWithSilentClient(t *testing.T) {
	t.Parallel()
	in, stop := io.Pipe()
	out, said := io.Pipe()
	ended := make(chan error, 1)
	runs, work := t.TempDir(), t.TempDir()
	go func() { ended <- Run(t.Context(), runs, work, "127.0.0.1:0", in, said) }()
	var core struct{ URL string }
	must(t, json.NewDecoder(out).Decode(&core))
	at, e := url.Parse(core.URL)
	must(t, e)
	began := time.Now() // from here, as the server gives up a silent client after 5 seconds anyway
	silent, e := net.Dial("tcp", at.Host)
	must(t, e)
	defer silent.Close()
	// Connections are taken in turn, so an answer to a later one says that it was taken.
	answer, e := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Get(core.URL)
	must(t, e)
	answer.Body.Close()
	stop.Close()
	must(t, <-ended)
	if took := time.Since(began); took > 4*time.Second {
		t.Fatal("the core took", took)
	}
}
