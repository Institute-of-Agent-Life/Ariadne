package serve

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func withDesk(t *testing.T) (*api, string) {
	t.Helper()
	work := t.TempDir()
	a := setup(t, t.TempDir(), work)
	var e error
	a.desk, e = openDesk(t.Context(), a.runs, a.store.work)
	must(t, e)
	t.Cleanup(a.desk.Close)
	return a, work
}

func (a *api) post(path string, body io.Reader) *httptest.ResponseRecorder {
	q := httptest.NewRequest("POST", path, body)
	q.Host = host
	q.Header.Set("Authorization", "Bearer "+token)
	q.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, q)
	return w
}

// A body that arrives after the core began to end changes nothing, whichever
// route it is for.
func TestLateBody(t *testing.T) {
	for _, route := range []string{"selections", "proposals", "runs", "authorizations", "tasks/agent-x/pause"} {
		t.Run(strings.ReplaceAll(route, "/", "-"), func(t *testing.T) {
			a, work := withDesk(t)
			before := snapshot(t, work)
			body, client := io.Pipe()
			got := make(chan *httptest.ResponseRecorder, 1)
			go func() { got <- a.post("/v1/"+route, body) }()
			_, e := io.WriteString(client, `{"request_id":`)
			must(t, e)
			a.desk.engine.halt()
			_, e = io.WriteString(client, `"late"}`)
			must(t, e)
			must(t, client.Close())
			if w := <-got; w.Code != 409 || !strings.Contains(w.Body.String(), "核心正在結束") {
				t.Fatal(w.Code, w.Body)
			}
			if after := snapshot(t, work); len(after) != len(before) {
				t.Fatal("something was written", len(before), len(after))
			}
			a.desk.engine.group.Wait() // nobody is left waiting
		})
	}
}

// The same address in other letters is the same request.
func TestSpelledPath(t *testing.T) {
	a, work := withDesk(t)
	for i, path := range []string{"/v1/tasks/agent-x/pause", "/v1/tasks/agent%2Dx/%70ause"} {
		id := "one" + string(rune('a'+i))
		a.post(path, strings.NewReader(`{"request_id":"`+id+`"}`))
		data, e := os.ReadFile(work + "/core-requests/" + id + ".json")
		must(t, e)
		var x done
		must(t, json.Unmarshal(data, &x))
		if x.What != "POST /v1/tasks/agent-x/pause" {
			t.Fatal(x.What)
		}
	}
}
