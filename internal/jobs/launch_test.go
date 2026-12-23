package jobs

import (
	"strings"
	"testing"
)

// Whoever started a supervisor hears why it gave up, and not only that it did.
func TestSupervisorSaysWhy(t *testing.T) {
	s := setup(t)
	j := &Job{ID: ID("gone")}
	must(t, s.Root.MkdirAll(j.dir(), 0700))
	e := s.Deliver(j, "nonce", func() {})
	if e == nil || !strings.Contains(e.Error(), "exit status 2") || !strings.Contains(e.Error(), "job.json") {
		t.Fatal(e)
	}
}
