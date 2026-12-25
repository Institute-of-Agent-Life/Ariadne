package policy

import (
	"os"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestIdentity(t *testing.T) {
	a := Executor{Kind: "cli", Tool: Tool{"test", "v1", "tool"}, Model: Model{"v", "m", "1"}, InstanceID: "i", Workdir: "work", Destinations: []string{"out"}}
	a.Workdir = t.TempDir()
	a.Tool.Path = a.Workdir + "/tool"
	if e := os.WriteFile(a.Tool.Path, []byte("v1"), 0700); e != nil {
		t.Fatal(e)
	}
	probe := func() (string, error) { return "device", nil }
	verified, e := Identify(a, a.Model, probe)
	if e != nil {
		t.Fatal(e)
	}
	for _, m := range []Model{{}, {"v", "another", "1"}} {
		other, e := Identify(a, m, probe)
		if e != nil || other.Executor.Model.Name != "unknown" || verified.Fingerprint == other.Fingerprint {
			t.Errorf("mismatch recognized as verified %v", m)
		}
	}
	if verified.Executor.InstanceID == "i" {
		t.Fatal("trusted asserted instance")
	}
	remote := a
	remote.Kind = "yuki"
	if _, e = Identify(remote, remote.Model, probe); e == nil {
		t.Fatal("unmeasured remote")
	}
	b := verified.Executor
	b.Workdir = "else"
	if b.Fingerprint() == verified.Fingerprint {
		t.Fatal("moved identity")
	}
}

func TestVolumes(t *testing.T) {
	r, _ := os.OpenRoot(t.TempDir())
	defer r.Close()
	s := &jobs.Store{Root: r}
	id := "one"
	probe := func(string) (string, error) { return id, nil }
	if e := CheckVolumes(s, "runs", probe); e != nil {
		t.Fatal(e)
	}
	for _, x := range []string{"two", ""} {
		id = x
		if e := CheckVolumes(s, "runs", probe); e == nil {
			t.Error("accepted replaced or offline volume", x)
		}
	}
}

func TestRecoveryVolume(t *testing.T) {
	r, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	s := &jobs.Store{Root: r}
	Attach(s, nil)
	runs := t.TempDir()
	b := jobs.Binding{Kind: "preview", Executor: Local(), TaskID: "task", RequestID: "q", StepKey: "s", OriginStep: "o"}
	if e = s.Locked(func() error { _, _, err := s.Begin(b, jobs.Task{ID: b.TaskID}, runs, 1, nil); return err }); e != nil {
		t.Fatal(e)
	}
	if e = r.WriteFile("policy/volumes.json", []byte(`["different","different"]`), 0600); e != nil {
		t.Fatal(e)
	}
	if err := s.Recover(); err == nil {
		t.Error("recovered on another volume")
	}
	j, e := s.Get(jobs.ID("q"))
	if e != nil || j.Exec != "intent" {
		t.Fatal("changed before identity check", e, j.Exec)
	}
}

func TestRefreshIdentity(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	s := &jobs.Store{Root: root}
	a := Executor{Kind: "model", Tool: Tool{"cli", "v1", "cli"}, InstanceID: "i", DeviceID: "device", Model: Model{"A", "B", "1"}}
	a = testIdentity(t, s, a)
	fp := a.Fingerprint()
	o := Object{Study: "s", Synthetic: jobs.Synthetic}
	p := Policy{Study: "s", Synthetic: jobs.Synthetic, Channels: map[string]Channel{"a": {fp, "trial", "summary"}}, Grants: []Grant{{ID: "g", Fingerprint: fp, Object: o, Action: "preview", ExpiresAt: time.Now().Add(time.Hour)}}}
	if e = Publish(s, p, true, 0); e != nil {
		t.Fatal(e)
	}
	AttachVerified(s, func(*jobs.Job) (Object, error) { return o, nil }, func() (string, error) { return a.DeviceID, nil })
	j := &jobs.Job{ID: "j", Binding: jobs.Binding{Kind: "preview", PolicyVersion: 1, GrantIDs: []string{"g"}, Executor: fp}}
	if e = s.Check(j); e != nil {
		t.Fatal(e)
	}
	a.DeviceID = "another"
	if e = s.Check(j); e == nil {
		t.Fatal("device changed")
	}
}
