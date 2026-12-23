package agent

import (
	"testing"
)

// A later core says where a task came to rest without advancing it, and says
// nothing once there is more to do.
func TestRest(t *testing.T) {
	t.Parallel()
	f := setup(t)
	id := f.task("rest", "model/normal.json")
	if st := f.Rest(id); st.State != "idle" {
		t.Fatal(st)
	}
	want := f.advance(id, "waiting", "authorization")
	sent := f.sent()
	later, e := Open(f.runs, f.work)
	must(t, e)
	t.Cleanup(func() { later.Close() })
	if st := later.Rest(id); st != want || f.sent() != sent {
		t.Fatal(st, want, f.sent()-sent)
	}
	_, e = f.AddInput(id, "more", "先等一下")
	must(t, e)
	if st := later.Rest(id); st.State != "idle" {
		t.Fatal(st)
	}
}
