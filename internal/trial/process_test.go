package trial

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/testdata/study"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel/testdata/t04"
)

type interrupt struct {
	Work, ID, When string
	Kind           Kind
	Request        json.RawMessage
}

func fixed(at string) func() time.Time { return func() time.Time { return instant(at) } }
func TestInterrupt(t *testing.T) {
	raw := os.Getenv("TRIAL_CHILD")
	if raw == "" {
		return
	}
	var x interrupt
	t04.Must(t, json.Unmarshal([]byte(raw), &x))
	s := Store{Workspace: x.Work, Study: Study{ID: "t04", Synthetic: true}, Clock: fixed(x.When)}
	s.rename = func(r *os.Root, a, b string) error {
		if strings.HasSuffix(b, "/start.json") || strings.HasSuffix(b, ".saved.json") {
			// Darwin can return from kill before the signal is delivered.
			// Do not run the next file operation while termination is pending.
			t04.Must(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
			select {}
		}
		return r.Rename(a, b)
	}
	if x.Kind == "" {
		var v Start
		study.Load(t, "sessions/old40/start", &v)
		_, e := s.Start("retry", "retry", v)
		t.Fatal("missed start", e)
	}
	_, e := s.save(x.ID, x.Kind, x.Request, t04.Read(t, x.Work+"/input"))
	t.Fatal("missed save", e)
}

func kill(t *testing.T, x interrupt) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestInterrupt$")
	cmd.Env = append(os.Environ(), "TRIAL_CHILD="+string(t04.JSON(t, x)))
	out, e := cmd.CombinedOutput()
	if e == nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected SIGKILL %v %s", e, out)
	}
}

func TestRestart(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	x := first(t, s)
	kill(t, interrupt{Work: s.Workspace})
	if _, e := os.Stat(s.Workspace + "/" + s.dir() + "/sessions/retry/start.json"); !os.IsNotExist(e) {
		t.Fatal("start published before rename", e)
	}
	var pending intent
	t04.Must(t, s.Read("pending.json", &pending))
	if pending.Path != "sessions/retry/start.json" {
		t.Fatal("start not reserved")
	}
	a, e := s.Start("retry", "retry", x)
	t04.Must(t, e)
	rows, e := s.Sessions()
	t04.Must(t, e)
	if a.Seq != 1 || len(rows) != 1 || a.CriteriaLock.Version != 1 {
		t.Fatal(rows)
	}
}
