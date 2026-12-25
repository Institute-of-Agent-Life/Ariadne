package assist

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// at runs do once when the store reaches a named boundary.
func (f *fixture) at(point string, do func()) {
	done := false
	f.s.Fault = func(name string) error {
		if name == point && !done {
			done = true
			do()
		}
		return nil
	}
}

// beforeStart lists the points at which an assistant has not run yet. At the
// last one its process waits at the gate.
var beforeStart = []string{"external-delivered", "assist-copied", "assist-ready", "assist-forked"}

func TestWithdrawnBeforeStart(t *testing.T) {
	var cases []string
	for _, point := range beforeStart {
		cases = append(cases, point+" revoke", point+" cancel", point+" takeover", point+" ending", point+" stop_decided-synced", point+" stop_decided", point+" unreadable", point+" other")
	}
	rounds(t, cases, func(f *fixture, name string) {
		t := f.T
		point, how, _ := strings.Cut(name, " ")
		f.body("agent edit_pipeline")
		before, e := budget.Status(f.s, refs.Study{ID: "t01", Synthetic: true}, "")
		must(t, e)
		ending, check := false, f.s.Check
		f.s.Check = func(j *jobs.Job) error {
			if ending {
				return errEnding
			}
			return check(j)
		}
		defer func() { f.s.Check = check }()
		f.at(point, func() {
			if how == "revoke" {
				f.publish(false)
			} else if how == "ending" {
				ending = true
			} else if how == "takeover" {
				// On record, before anyone asked the job to stop.
				held := jobs.Takeover{Schema: "ariadne.takeover/v1", ID: jobs.TakeoverID(f.binding.RequestID), RequestID: f.binding.RequestID, TaskID: f.binding.TaskID, Study: "t01", Synthetic: jobs.Synthetic, By: "r", Researcher: policy.Local()}
				must(t, f.s.Locked(func() error { return f.s.CreateLocked("takeovers/"+held.ID+".json", held) }))
			} else if how == "cancel" {
				must(t, f.s.Control(jobs.ID(f.binding.RequestID), "stop"))
			} else {
				// Decided, and the core that took the decision died before it asked.
				id, at, cut := jobs.ID(f.binding.RequestID), how, errors.New("cut")
				if how == "unreadable" || how == "other" {
					id, at = jobs.ID("other-"+f.binding.RequestID), "stop_decided"
				}
				other := &jobs.Store{Root: f.s.Root, Fault: func(name string) error {
					if name == at {
						return cut
					}
					return nil
				}}
				if e := other.Stop("enough", "task", id); !errors.Is(e, cut) {
					t.Fatal(e)
				}
				if how == "unreadable" {
					must(t, f.s.Root.Rename("tasks/task/stops/"+id+".json", "tasks/task/stops/"+jobs.ID(f.binding.RequestID)+".json"))
				}
			}
		})
		_, e = f.r.Start(f.binding)
		if how == "other" {
			if j := f.job(); e != nil || j.Outcome != "succeeded" || len(f.lines("launches")) != 1 {
				t.Fatal("not the same work", e, j.Exec, f.lines("launches"))
			}
			return
		}
		if how == "unreadable" {
			j := f.job()
			if e == nil || !j.NeverRan() || len(f.lines("launches")) != 0 || len(f.changeFiles()) != f.kept {
				t.Fatal(e, j.Exec, f.lines("launches"))
			}
			// The store reads every decision again before it goes on.
			must(t, f.s.Root.Remove("tasks/task/stops/"+j.ID+".json"))
			return
		}
		if how == "takeover" {
			j := f.job()
			if !errors.Is(e, jobs.ErrTaken) || j.Exec != "abandoned" || len(f.lines("launches")) != 0 || len(f.changeFiles()) != f.kept {
				t.Fatal(e, j.Exec, f.lines("launches"))
			}
			// The next round uses the same task.
			_, e = f.s.HandBack("task", jobs.Handback{TakeoverID: jobs.TakeoverID(f.binding.RequestID), RequestID: "back", By: "r"})
			must(t, e)
			return
		}
		j := f.job()
		if how == "ending" {
			ending = false
			again, err := f.r.Start(f.binding)
			if !errors.Is(e, errEnding) || err != nil || !again.NeverRan() || again.CostState != "settled" || len(f.lines("launches")) != 0 || len(f.changeFiles()) != f.kept {
				t.Fatal(e, err, again, f.lines("launches"))
			}
			return
		}
		st, err := budget.Status(f.s, refs.Study{ID: "t01", Synthetic: true}, "")
		must(t, err)
		if !errors.Is(e, ErrStopped) || j.Exec != "abandoned" || !j.StopRequested || j.Accepted != "" || len(f.lines("launches")) != 0 || st.Count != before.Count {
			t.Fatal(e, j.Exec, j.Accepted, f.lines("launches"), st)
		}
		_, e = f.s.Root.Lstat(copyDir(j.ID))
		if (point == "external-delivered") != errors.Is(e, os.ErrNotExist) {
			t.Fatal("copy", e)
		}
		if len(f.changeFiles()) != f.kept || !slices.Contains(f.result().codes(), "stopped") {
			t.Fatal(f.result())
		}
		if said, e := f.s.Stops("task", j.ID); e != nil || (len(said) == 1) != strings.HasPrefix(how, "stop_decided") {
			t.Fatal("not kept", said, e)
		}
		// A new grant does not bring the old job back.
		f.publish(true)
		if again, e := f.r.Start(f.binding); e != nil || again.Exec != "abandoned" || len(f.lines("launches")) != 0 {
			t.Fatal(e)
		}
	})
}

var errEnding = errors.New("the core is ending")

func TestStopRunning(t *testing.T) {
	const busy = "echo '# n' >>scripts/clean.py; echo up >\"$T/up\"; while :; do sleep 0.05; done"
	cases := map[string]struct {
		body, how, state, outcome, signal string
	}{
		"revoked":            {busy, "revoke", "stopped", "stopped", "terminated"},
		"cancelled":          {busy, "cancel", "stopped", "stopped", "terminated"},
		"ignores the signal": {"trap '' TERM; " + busy, "cancel", "stopped", "stopped", "killed"},
		"child ignores it":   {"(trap '' TERM; echo up >\"$T/up\"; while :; do sleep 0.05; done) & wait", "cancel", "stopped", "stopped", "terminated"},
		"exits with zero":    {"trap 'exit 0' TERM; " + busy, "cancel", "stopped", "stopped", ""},
		"suspended":          {"echo '# n' >>scripts/clean.py; echo up >\"$T/up\"; kill -STOP $$", "cancel", "stopped", "stopped", "terminated"},
		"too long":           {"trap '' TERM; " + busy, "", "timeout", "failed", "killed"},
		"killed":             {"echo '# n' >>scripts/clean.py; kill -9 $$", "", "killed", "failed", "killed"},
	}
	rounds(t, slices.Collect(keys(cases)), func(f *fixture, name string) {
		c := cases[name]
		f.body(c.body)
		os.Remove(f.tools + "/up")
		f.r.Channel.Limit = 40 * time.Second
		if name == "too long" {
			f.r.Channel.Limit = 8 * time.Second // long enough to come up on a busy machine
		}
		// Only one that ignores the signal has to use up its time to end.
		if f.r.Channel.Grace = 20 * time.Second; strings.Contains(c.body, "trap '' TERM") {
			f.r.Channel.Grace = 300 * time.Millisecond
		}
		asked := make(chan error, 1)
		if c.how == "" {
			asked <- nil
		} else {
			go func() {
				for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
					if _, e := os.Stat(f.tools + "/up"); e == nil {
						if c.how == "cancel" {
							asked <- f.s.Control(jobs.ID(f.binding.RequestID), "stop")
							return
						}
						root, e := os.OpenRoot(f.ws)
						if e == nil {
							defer root.Close()
							other := attached(root)
							var p policy.Policy
							if p, e = policy.Current(other, refs.Study{ID: "t01", Synthetic: true}); e == nil {
								p.Grants = nil
								e = policy.Publish(other, p, true, p.Version)
							}
						}
						asked <- e
						return
					}
				}
				asked <- errors.New("the assistant never came up")
			}()
		}
		began := time.Now()
		j, r := f.start()
		must(f.T, <-asked)
		if j.Outcome != c.outcome || r.Exit.State != c.state || r.CodeChange != "" || len(f.changeFiles()) != f.kept || r.Exit.Signal != c.signal {
			f.Fatalf("%s %+v", j.Outcome, r)
		}
		if name != "child ignores it" && len(r.Changes) != 1 {
			f.Fatal("the edits are not listed", r.Changes)
		}
		if took := time.Since(began); took > 25*time.Second {
			f.Fatal("too slow", took)
		}
		f.finished()
		if c.how == "revoke" {
			f.publish(true)
		}
	})
}

// The reserved time counts from the start of the process. The channel can only
// shorten it.
func TestReservedTime(t *testing.T) {
	t.Parallel()
	f := setup(t, "sleep 30")
	const reserved = 10 * time.Second
	f.seconds(func() int64 { return int64(reserved / time.Second) })
	var began time.Time
	// The time runs while the start is being recorded, and is over before that ends.
	f.at("assist-started", func() { time.Sleep(reserved + 100*time.Millisecond); began = time.Now() })
	j, r := f.start()
	if took := time.Since(began); r.Exit.State != "timeout" || j.Receipt.Reason != "timeout" || took >= reserved {
		t.Fatal(r.Exit, took)
	}
	x := &work{Runner: f.r, wall: 5 * time.Second}
	for limit, want := range map[time.Duration]time.Duration{0: x.wall, time.Second: time.Second, time.Hour: x.wall} {
		f.r.Channel.Limit = limit
		if got := x.limit(); got != want {
			t.Error(limit, got)
		}
	}
}

// seconds changes the time that the job asks for.
func (f *fixture) seconds(n func() int64) {
	policy.Attach(f.s, func(*jobs.Job) (policy.Object, error) {
		o := object()
		o.WallSeconds = n()
		return o, nil
	})
}

// The time that was set aside does not change with what the job is read as later.
func TestReservedTimeChanges(t *testing.T) {
	var names []string
	for _, at := range beforeStart {
		names = append(names, at+" longer", at+" shorter")
	}
	rounds(t, names, func(f *fixture, name string) {
		at, how, _ := strings.Cut(name, " ")
		seconds, later := int64(30), int64(60)
		if how == "shorter" {
			later = 1
		}
		f.seconds(func() int64 { return seconds })
		f.at(at, func() { seconds = later })
		n := len(f.lines("launches"))
		if _, e := f.r.Start(f.binding); !errors.Is(e, ErrSetting) || len(f.lines("launches")) != n {
			f.Fatal(e)
		}
		j := f.job()
		if _, e := budget.Held(f.s, j.ID); j.Exec != "abandoned" || !errors.Is(e, jobs.ErrConflict) {
			f.Fatal("still reserved", j.Exec, e)
		}
	})
}

// Slow records after the start neither give more time nor take any away.
func TestEndDecides(t *testing.T) {
	t.Parallel()
	x := &work{Runner: &Runner{Store: attached(nil)}, job: &jobs.Job{}, wall: time.Minute}
	for name, c := range map[string]struct {
		early time.Duration // the start, moved so that the limit passes around the end
		state string
	}{
		"in time": {time.Minute - 50*time.Millisecond, "exited"},
		"late":    {time.Minute + 50*time.Millisecond, "timeout"},
	} {
		for range 40 { // both signals are ready, and select takes either
			p := newProcess([]string{"/usr/bin/true"}, "/", nil, "")
			must(t, p.start())
			p.open()
			<-p.exited
			p.began = p.ended.Add(-c.early)
			time.Sleep(60 * time.Millisecond)
			if got := x.watch(p); got.State != c.state {
				t.Fatal(name, got)
			}
		}
	}
	f := setup(t, `sleep 2; agent edit_pipeline`)
	f.r.Channel.Limit = time.Second
	f.at("assist-started", func() { time.Sleep(3 * time.Second) })
	j, r := f.start()
	if r.Exit.State != "timeout" || j.Outcome != "failed" || r.CodeChange != "" || len(f.changeFiles()) != 0 {
		t.Fatal(r.Exit, j.Outcome)
	}
}

// A core that lost sight of its assistant cannot say that its process is gone.
// Its bill may arrive all the same.
func TestLostSlot(t *testing.T) {
	t.Parallel()
	f := setup(t, "agent edit_pipeline")
	p, e := policy.Current(f.s, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	p.Grants[0].Limits.Processes = 1
	must(t, policy.Publish(f.s, p, true, p.Version))
	second := f.stage("second")
	second.OriginStep = "other"
	f.s.Fault = func(name string) error {
		if name == "assist-started" {
			return jobs.ErrUnverified
		}
		return nil
	}
	if _, e = f.r.Start(f.binding); !errors.Is(e, jobs.ErrUnverified) {
		t.Fatal(e)
	}
	f.s.Fault = nil
	j := f.job()
	if j.Exec != "unverified" {
		t.Fatal(j.Exec)
	}
	must(t, f.s.Settle(j.ID, "late", 3))
	if st, e := budget.Status(f.s, refs.Study{ID: "t01", Synthetic: true}, ""); e != nil || st.Processes != 1 || st.Consumed != 3 || st.Committed != 0 {
		t.Fatal(e, st)
	}
	// The first one may have been stopped before it could leave a line.
	launches := len(f.lines("launches"))
	if j, e := f.r.Start(second); !errors.Is(e, budget.ErrLimit) || len(f.lines("launches")) != launches {
		t.Fatal(e, j)
	}
	must(t, f.s.Resolve(j.ID, jobs.Resolution{Outcome: "failed", Reason: "已確認結束"}))
	if st, e := budget.Status(f.s, refs.Study{ID: "t01", Synthetic: true}, ""); e != nil || st.Processes != 0 {
		t.Fatal(e, st)
	}
	third := f.stage("third")
	third.OriginStep = "last"
	if j, e := f.r.Start(third); e != nil || j.Exec != "exited" || len(f.lines("launches")) != launches+1 {
		t.Fatal(e, j)
	}
}

// An assistant takes one of the granted process slots until it has ended.
func TestProcessSlots(t *testing.T) {
	t.Parallel()
	f := setup(t, `echo up >"$T/up"; while [ ! -e "$T/go" ]; do sleep 0.02; done`)
	p, e := policy.Current(f.s, refs.Study{ID: "t01", Synthetic: true})
	must(t, e)
	p.Grants[0].Limits.Processes = 1
	must(t, policy.Publish(f.s, p, true, p.Version))
	second := f.stage("second")
	second.OriginStep = "other"
	done := make(chan error, 1)
	go func() { _, e := f.r.Start(f.binding); done <- e }()
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, e := os.Stat(f.tools + "/up"); e == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("not started")
		}
	}
	j, e := f.r.Start(second)
	if len(f.lines("launches")) != 1 {
		t.Error("two assistants at once")
	}
	t.Log(j, e)
	must(t, os.WriteFile(f.tools+"/go", nil, 0600))
	must(t, <-done)
	// Its cost is still unknown, but its process is gone.
	third := f.stage("third")
	third.OriginStep = "last"
	if j, e = f.r.Start(third); e != nil || j.Exec != "exited" || len(f.lines("launches")) != 2 || f.job().CostState != "unknown" {
		t.Fatal(e, j, f.lines("launches"))
	}
}

// The content was checked under a policy that has since become narrower.
func TestNarrowedDisclosure(t *testing.T) {
	cases := []string{"external-delivered level", "assist-ready level", "assist-forked level", "external-delivered grant", "assist-ready grant", "assist-forked grant", "assist-ready kept", "assist-ready doubt"}
	rounds(t, cases, func(f *fixture, name string) {
		t := f.T
		f.body("agent edit_pipeline")
		point, how, _ := strings.Cut(name, " ")
		id := strings.ReplaceAll(name, " ", "-")
		narrow := func(level string, grants ...policy.Grant) {
			p, e := policy.Current(f.s, refs.Study{ID: "t01", Synthetic: true})
			must(t, e)
			p.Channels["fake"] = policy.Channel{Fingerprint: f.fp, Autonomy: "explore", Egress: level}
			p.Grants = append([]policy.Grant{{ID: "edit", Fingerprint: f.fp, Action: "assist_code", Object: object(), ExpiresAt: time.Now().Add(time.Hour)}}, grants...)
			must(t, policy.Publish(f.s, p, true, p.Version))
		}
		before := f.access
		defer func() { f.access = before; f.publish(true) }()
		if how == "level" {
			narrow("full")
			f.access.Level = "full"
			f.binding = f.stage(id)
			f.at(point, func() { narrow("summary") })
		} else {
			read := f.excerpt()
			narrow("excerpt", read)
			f.access.Level, f.access.Selection, f.access.GrantID = "excerpt", read.Object.Selection, read.ID
			f.binding = f.stage(id)
			f.at(point, func() {
				if how == "grant" {
					narrow("excerpt")
				} else if how == "doubt" {
					f.doubtful(textID(id), "earlier")
				}
			})
		}
		f.binding.OriginStep = id
		j, e := f.r.Start(f.binding)
		if how == "kept" {
			// Two deliveries used the grant up. Looking again costs nothing.
			if e != nil || j.Receipt.Reason != "code_only" {
				t.Fatal(e, f.result())
			}
			return
		}
		if how == "doubt" {
			// An earlier delivery may have used the grant up. That is for the researcher to
			// settle, who learns which one it is.
			reasons := f.result().Reasons
			if !errors.Is(e, jobs.ErrUnverified) || errors.Is(e, ErrWithdrawn) || len(f.lines("launches")) != 0 || len(reasons) != 1 || !strings.Contains(reasons[0].Detail, "egress/earlier.json") {
				t.Fatal(e, reasons, f.lines("launches"))
			}
			return
		}
		if !errors.Is(e, ErrWithdrawn) || f.job().Exec != "abandoned" || len(f.lines("launches")) != 0 || !slices.Contains(f.result().codes(), "disclosure_withdrawn") {
			t.Fatal(e, f.job().Exec, f.lines("launches"))
		}
	})
}

// doubtful repeats a delivery as one of before studies said whether they are synthetic,
// made from a run that is not known here.
func (f *fixture) doubtful(id, name string) {
	f.Helper()
	must(f.T, f.s.Root.Mkdir("egress/"+name, 0700))
	f.Cleanup(func() { must(f.T, f.s.Root.Remove("egress/"+name)) })
	for _, file := range []string{"egress/requests/%s.json", "egress/%s/content.json", "egress/%s.json"} {
		raw, e := f.s.Root.ReadFile(fmt.Sprintf(file, id))
		must(f.T, e)
		raw = []byte(strings.NewReplacer(id, name, `,"synthetic":true`, "", study.sha, strings.Repeat("0", 64)).Replace(string(raw)))
		must(f.T, f.s.Root.WriteFile(fmt.Sprintf(file, name), raw, 0600))
		f.Cleanup(func() { must(f.T, f.s.Root.Remove(fmt.Sprintf(file, name))) })
	}
}

// excerpt selects one comment and returns a grant for exactly two readings.
func (f *fixture) excerpt() policy.Grant {
	f.Helper()
	run := lineage.Open(study.runs + "/" + study.run)
	rows := strings.Split(readAll(f.T, study.source+"/data")["comments.csv"], "\n")
	key := strings.Split(rows[1], ",")[0]
	rec, e := run.Record(key)
	must(f.T, e)
	text, request := *rec.Text, strings.Repeat("a", 32)
	id := "sel-" + digest([]byte(study.run + "\n" + request))[:32]
	d := run.Declaration
	file := []byte(encode(map[string]any{"schema": "ariadne.selection/v1", "id": id, "request_id": request, "synthetic": d.Synthetic,
		"context": map[string]any{"study": d.Study.ID, "branch": d.Branch.ID, "run": study.run},
		"items":   []any{map[string]any{"run": study.run, "record": key, "start": 0, "end": len([]rune(text)), "text": text, "record_sha256": digest([]byte(text)), "unit": *rec.Unit}}}))
	must(f.T, f.s.Root.MkdirAll("selections/"+id, 0700))
	must(f.T, f.s.Root.WriteFile("selections/"+id+"/selection.json", file, 0600))
	return policy.Grant{ID: "read-" + fmt.Sprint(f.round), Fingerprint: f.fp, Action: "read_excerpt", Limits: budget.Limits{Count: 2}, ExpiresAt: time.Now().Add(time.Hour),
		Object: policy.Object{Study: "t01", Synthetic: jobs.Synthetic, BaseRunSHA256: study.sha, Selection: id, SelectionSHA256: digest(file)}}
}

// The deliveries were made for one study and channel, the grant for another.
func TestOtherGrant(t *testing.T) {
	t.Parallel()
	want := map[string]error{"study": ErrCopy, "same id": ErrCopy, "channel": ErrWithdrawn}
	granted := func(id string, kind jobs.StudyKind) func(*fixture) policy.Policy {
		return func(f *fixture) policy.Policy {
			o := object()
			o.Study, o.Synthetic = id, kind
			f.s.ResourceObject = func(*jobs.Job) (json.RawMessage, error) { return json.Marshal(o) }
			return policy.Policy{Study: id, Synthetic: kind, Channels: map[string]policy.Channel{"fake": {Fingerprint: f.fp, Autonomy: "explore", Egress: "summary"}},
				Grants: []policy.Grant{{ID: "edit", Fingerprint: f.fp, Action: "assist_code", Object: o, ExpiresAt: time.Now().Add(time.Hour)}}}
		}
	}
	for name, edit := range map[string]func(*fixture) policy.Policy{
		"study":   granted("t02", jobs.Synthetic),
		"same id": granted("t01", jobs.Real),
		"channel": func(f *fixture) policy.Policy {
			p, e := policy.Current(f.s, refs.Study{ID: "t01", Synthetic: true})
			must(f.T, e)
			p.Channels["other"] = p.Channels["fake"]
			delete(p.Channels, "fake")
			c, e := budget.Current(f.s)
			must(f.T, e)
			must(f.T, budget.Publish(f.s, budget.Config{Prices: map[string]int64{"other/assist_code": 5}}, true, c.Version))
			return p
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, "agent edit_pipeline")
			p := edit(f)
			must(t, policy.Publish(f.s, p, true, p.Version))
			_, e := f.r.Start(f.binding)
			if !errors.Is(e, want[name]) || f.job().Exec != "abandoned" || len(f.lines("launches")) != 0 {
				t.Fatal(e, f.lines("launches"))
			}
		})
	}
}

// The runs folder is on another volume than the one that was pinned.
func TestAnotherVolume(t *testing.T) {
	cases := []string{"start", "continue"}
	rounds(t, cases, func(f *fixture, name string) {
		t := f.T
		volume := "one"
		f.body("agent edit_pipeline")
		f.r.uuid = func(path string) (string, error) {
			if path == f.r.Runs {
				return volume, nil
			}
			return policy.VolumeUUID(path)
		}
		f.s.Root.Remove("policy/volumes.json")
		must(t, f.s.Locked(func() error { return policy.CheckVolumes(f.s, f.r.Runs, f.r.uuid) }))
		run := func() error { _, e := f.r.Start(f.binding); return e }
		if name == "continue" {
			c, e := budget.Current(f.s)
			must(t, e)
			must(t, budget.Publish(f.s, budget.Config{Prices: map[string]int64{}}, true, c.Version))
			defer func() {
				must(t, budget.Publish(f.s, budget.Config{Prices: map[string]int64{"fake/assist_code": 5}}, true, c.Version+1))
			}()
			must(t, run())
			id := jobs.ID(f.binding.RequestID)
			must(t, budget.Confirm(f.s, id, 9, true))
			run = func() error { _, e := f.s.ContinueExternal(id, f.r.Execute); return e }
		}
		volume = "two"
		if e := run(); !errors.Is(e, jobs.ErrUnverified) || len(f.lines("launches")) != 0 || f.job().Exec != "abandoned" {
			t.Fatal(e, f.job().Exec, f.lines("launches"))
		}
		f.s.Root.Remove("policy/volumes.json")
	})
}

// session starts a child in its own session. The leader exits at once.
const session = `
import os, sys, time
if os.fork():
    os._exit(0)
os.setsid()
with open(sys.argv[1], "w") as f:
    f.write(str(os.getpid()))
mode = sys.argv[2]
end = time.time() + 60
stream = open("scripts/clean.py", "a") if mode == "open" else None
if mode == "reading":
    stream = open("scripts/clean.py")
    os.chdir("/")
if mode == "hidden":
    stream = open("scripts/shut/a.py")
    os.chdir("/")
if mode == "elsewhere":
    for fd in range(3):
        os.close(fd)
    path = os.path.abspath("scripts/clean.py")
    os.chdir("/")
while time.time() < end:
    if mode == "elsewhere":
        with open(path, "a") as f:
            f.write("# late\n")
    time.sleep(0.01)
`

func TestDetachedChildren(t *testing.T) {
	codes := map[string]string{"same group": "", "idle": "process_in_copy", "open": "process_in_copy", "elsewhere": "still_changing"}
	rounds(t, slices.Collect(keys(codes)), func(f *fixture, mode string) {
		t := f.T
		if mode == "same group" {
			f.body("(while :; do sleep 0.02; done) & agent edit_pipeline")
			if j, r := f.start(); j.Outcome != "succeeded" || r.CodeChange == "" {
				t.Fatalf("%+v", r)
			}
			f.finished()
			return
		}
		os.Remove(f.tools + "/child")
		f.body(`/usr/bin/python3 -I "$T/session.py" "$T/child" ` + mode + `
while [ ! -s "$T/child" ]; do sleep 0.02; done
agent edit_pipeline`)
		must(t, os.WriteFile(f.tools+"/session.py", []byte(session), 0600))
		defer func() {
			f.sweep("child")
			for _, pid := range f.lines("child") {
				for end := time.Now().Add(3 * time.Second); exec.Command("ps", "-p", pid).Run() == nil; time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						t.Error("child still running", pid)
						break
					}
				}
			}
		}()
		j, r := f.start()
		f.refused(j, r, codes[mode])
		f.finished()
	})
}

func TestSharedOrigin(t *testing.T) {
	t.Parallel()
	f := setup(t, "agent edit_pipeline")
	yuki := jobs.Binding{Kind: "yuki", RequestID: "remote", TaskID: "task", StepKey: "remote", OriginStep: "origin", Executor: f.fp, GrantIDs: []string{"edit"}, PolicyVersion: 1,
		Yuki: &jobs.YukiBinding{Origin: "https://example.invalid", Operation: "message", PayloadHash: digest(nil)}}
	// Without policy the job layer alone must refuse the second executor.
	root, e := os.OpenRoot(f.ws)
	must(t, e)
	defer root.Close()
	bare := &jobs.Store{Root: root}
	tried := false
	f.at("assist-started", func() {
		tried = true
		_, e := bare.ExecuteExternal(yuki, func(*jobs.Job) error { t.Error("delegated twice"); return nil })
		if !errors.Is(e, jobs.ErrConflict) {
			t.Error(e)
		}
	})
	if j, _ := f.start(); !tried || j.Outcome != "succeeded" {
		t.Fatal(tried, j.Outcome)
	}
}

func TestWaitingForPrice(t *testing.T) {
	t.Parallel()
	f := setup(t, "agent edit_pipeline")
	must(t, budget.Publish(f.s, budget.Config{Prices: map[string]int64{}}, true, 1))
	j, e := f.r.Start(f.binding)
	must(t, e)
	if j.Waiting != "budget_confirm" || len(f.lines("launches")) != 0 {
		t.Fatal(j.Exec, j.Waiting)
	}
	must(t, budget.Confirm(f.s, j.ID, 9, true))
	if j, e = f.s.ContinueExternal(j.ID, f.r.Execute); e != nil || j.Outcome != "succeeded" || len(f.lines("launches")) != 1 {
		t.Fatal(e, j)
	}
}

// crashPoints says how often the assistant runs before the core dies there. The
// work starts at once, or after its cost was confirmed or its risk accepted.
var crashPoints = map[string]int{"intent-synced": 0, "intent": 0, "intent cost": 0, "intent risk": 0, "external-delivered": 0, "assist-copied": 0, "assist-ready": 0, "assist-forked": 0, "assist-started": 1, "assist-exited": 1, "assist-content": 1, "assist-change": 1}

// crashChild is the core in another process. It dies at one boundary.
func crashChild() {
	study.source, study.runs, study.run = os.Getenv("ASSIST_SOURCE"), os.Getenv("ASSIST_RUNS"), os.Getenv("ASSIST_RUN")
	fail := func(e error) {
		if e != nil {
			fmt.Println(e)
			os.Exit(2)
		}
	}
	fail(openStudy())
	root, e := os.OpenRoot(os.Getenv("ASSIST_WORK"))
	fail(e)
	s := attached(root)
	var b jobs.Binding
	fail(decode(os.Getenv("ASSIST_BINDING"), &b))
	s.Fault = func(name string) error {
		if name == os.Getenv("ASSIST_CRASH") {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			<-time.After(10 * time.Second)
		}
		return nil
	}
	id, r := jobs.ID(b.RequestID), newRunner(s)
	switch os.Getenv("ASSIST_WAY") {
	case "cost":
		_, e = s.ContinueExternal(id, r.Execute)
	case "risk":
		_, e = s.ContinueRiskExternal(id, func(*jobs.Job) error { return nil }, r.Execute)
	default:
		_, e = r.Start(b)
	}
	fail(e)
	fail(errors.New("not interrupted"))
}

func TestCoreDies(t *testing.T) {
	rounds(t, slices.Collect(keys(crashPoints)), func(f *fixture, name string) {
		t, launches := f.T, crashPoints[name]
		point, way, _ := strings.Cut(name, " ")
		f.body("agent edit_pipeline")
		if way != "" {
			check, reserve := f.s.Check, f.s.Reserve
			if way == "cost" {
				f.s.Reserve = func(*jobs.Job) error { return jobs.ErrBudget }
			} else {
				f.s.Check = func(*jobs.Job) error { return jobs.ErrRisk }
			}
			j, e := f.r.Start(f.binding)
			f.s.Check, f.s.Reserve = check, reserve
			if e != nil || j.Waiting == "" {
				t.Fatal(e, j)
			}
		}
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "ASSIST_WAY="+way, "ASSIST_CRASH="+point, "ASSIST_WORK="+f.ws, "ASSIST_SOURCE="+study.source, "ASSIST_RUNS="+study.runs, "ASSIST_RUN="+study.run, "ASSIST_BINDING="+encode(f.binding))
		out, _ := c.CombinedOutput()
		if ws, ok := c.ProcessState.Sys().(syscall.WaitStatus); !ok || ws.Signal() != syscall.SIGKILL {
			t.Fatal(c.ProcessState, string(out))
		}
		// The assistant outlives the core here. Let it end before the check.
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			started := f.lines("pids")
			if len(started) == launches && !slices.ContainsFunc(started, func(pid string) bool {
				var n int
				fmt.Sscan(pid, &n)
				return syscall.Kill(-n, 0) == nil
			}) {
				break
			}
			if time.Now().After(end) {
				t.Fatal("assistant", started)
			}
		}
		// So can the shell at its gate. Until it is gone the locks of the job may
		// still be held, and recovery rightly leaves such a job for the next time.
		for _, name := range []string{"delivery.lock", "run.lock"} {
			f.unheld("jobs/" + jobs.ID(f.binding.RequestID) + "/" + name)
		}
		store, runner := f.s, f.r
		defer func() { f.s, f.r = store, runner }()
		for range 2 {
			root, e := os.OpenRoot(f.ws)
			must(t, e)
			defer root.Close()
			f.s = attached(root)
			must(t, f.s.Recover())
			f.r = newRunner(f.s)
			j, e := f.r.Start(f.binding)
			must(t, e)
			held, e := budget.Status(f.s, refs.Study{ID: "t01", Synthetic: true}, "")
			must(t, e)
			if len(f.lines("launches")) != launches {
				t.Fatal("started again", f.lines("launches"))
			}
			if launches == 0 && (!j.NeverRan() || j.CostState != "settled" || held.Queued != 0 || Leftover(f.s, j) != "") {
				t.Fatal("it never ran", j.Exec, j.Outcome, j.CostState, held, Leftover(f.s, j))
			}
			if launches > 0 && (j.Exec != "unverified" || j.Outcome == "succeeded" || j.CostState != "unknown") {
				t.Fatal(j.Exec, j.Outcome, j.CostState)
			}
		}
		stored := f.changeFiles()[f.kept:]
		records := slices.DeleteFunc(slices.Clone(stored), func(n string) bool { return !strings.HasSuffix(n, ".json") })
		if (len(stored) > 0) != (point == "assist-content" || point == "assist-change") || (len(records) == 1) != (point == "assist-change") {
			t.Fatal(stored)
		}
		for _, name := range records {
			raw, e := f.s.Root.ReadFile(name)
			must(t, e)
			base := map[string]string{}
			must(t, scripts(base))
			if _, e = policy.ChangedObject(object(), base, raw); e != nil {
				t.Fatal("half a record", e)
			}
		}
		f.finished()
		if launches == 0 {
			// Nothing ran, so another request may take the same step.
			was := f.binding
			f.next(t)
			f.body("agent edit_pipeline")
			f.binding.OriginStep = was.OriginStep
			if j, _ := f.start(); j.Outcome != "succeeded" || len(f.lines("launches")) != 1 {
				t.Fatal(j.Exec, j.Outcome)
			}
		}
	})
}

// Every name and value the assistant could echo is kept out of what is saved.
func TestNothingRestrictedIsSaved(t *testing.T) {
	t.Parallel()
	rows := strings.Split(readAll(t, study.source+"/data")["comments.csv"], "\n")
	record := strings.Split(rows[1], ",")
	f := setup(t, `echo '`+record[6]+`'
echo '`+record[0]+`' >&2
echo "$`+secretName+`" >scripts/kept.py
echo "$`+secretName+`" >"scripts/$`+secretName+`.py"
mkdir -p "scripts/dir-$`+secretName+`/deep"; echo 1 >"scripts/dir-$`+secretName+`/deep/a.txt"
ln -s "/nowhere/$`+secretName+`" scripts/link.py
echo "$`+secretName+`" >scripts/closed.py; chmod 000 scripts/closed.py
mkdir scripts/shut; echo "$`+secretName+`" >scripts/shut/a.py; chmod 000 scripts/shut
echo "$`+secretName+`" >>data/units.csv
echo 1 >'scripts/`+record[0]+`.txt'
agent edit_pipeline`)
	// What the assistant saw is searched before it adds its own files.
	var seen map[string]string
	f.at("assist-ready", func() { seen = readAll(t, f.ws+"/"+copyDir(jobs.ID("request"))) })
	j, r := f.start()
	f.refused(j, r, "credential")
	for _, code := range []string{"log_withheld", "name_withheld"} {
		if !slices.Contains(r.codes(), code) {
			t.Error("missing", code, r.codes())
		}
	}
	// All that this package writes is searched, and the copy as it was delivered.
	// What the assistant typed into it afterwards never left this machine.
	saved := map[string]string{}
	for name, text := range seen {
		saved["seen/"+name] = text
	}
	for name, text := range readAll(t, f.ws+"/"+folder(j.ID)) {
		if !strings.HasPrefix(name, "copy/") {
			saved[name] = text
		}
	}
	for _, id := range []string{copyID("request"), textID("request")} {
		for name, text := range readAll(t, f.ws+"/egress/"+id) {
			saved[id+"/"+name] = text
		}
	}
	if len(saved) < 10 {
		t.Fatal("too little to search", len(saved))
	}
	for name, text := range saved {
		saved[name] = digests.ReplaceAllString(name+"\n"+text, "-")
	}
	searched := 0
	for _, row := range rows[1:] {
		cells := strings.Split(row, ",")
		if len(cells) < 7 {
			continue
		}
		searched++
		for name, text := range saved {
			for _, value := range []string{cells[0], cells[5], cells[6]} {
				if strings.Contains(text, value) {
					t.Fatalf("%q in %s", value, name)
				}
			}
		}
	}
	if searched != 980 {
		t.Fatal(searched)
	}
	f.noSecret()

	// The value does not appear in errors either.
	g := setup(t, "true")
	for _, name := range []string{secretValue, "ARIADNE_TEST_UNSET", "HOME"} {
		g.next(t)
		g.r.Channel.Credential = name
		if _, e := g.r.Start(g.binding); !errors.Is(e, ErrSetting) || strings.Contains(e.Error(), secretValue) {
			t.Fatal(e)
		}
		if len(g.lines("launches")) != 0 || g.job().Exec != "abandoned" {
			t.Fatal("started")
		}
	}
	g.noSecret()
}

// A core that died before the search leaves it to the next start.
func TestSweep(t *testing.T) {
	t.Parallel()
	f := setup(t, `echo "$`+secretName+`" >scripts/kept.py; (sleep 2) & agent edit_pipeline`)
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "ASSIST_CRASH=assist-exited", "ASSIST_WORK="+f.ws, "ASSIST_SOURCE="+study.source, "ASSIST_RUNS="+study.runs, "ASSIST_RUN="+study.run, "ASSIST_BINDING="+encode(f.binding))
	c.CombinedOutput()
	kept := f.ws + "/" + copyDir(jobs.ID("request")) + "/scripts/kept.py"
	if raw, e := os.ReadFile(kept); e != nil || !strings.Contains(string(raw), secretValue) {
		t.Fatal("nothing to clean", e)
	}
	must(t, f.r.Sweep())
	if _, e := os.Stat(kept); e != nil {
		t.Fatal("cleaned while the job was open")
	}
	must(t, f.s.Recover())
	held, e := os.OpenFile(kept, os.O_WRONLY|os.O_APPEND, 0)
	must(t, e)
	if e = f.r.Sweep(); !errors.Is(e, jobs.ErrUnverified) {
		t.Error("cleaned while a process used the copy", e)
	}
	must(t, held.Close())
	// Without the old value there is nothing to search for.
	mark := f.ws + "/" + folder(jobs.ID("request")) + "/" + credentialFile
	was, e := os.ReadFile(mark)
	must(t, e)
	must(t, os.WriteFile(mark, []byte(marked(jobs.ID("request"), secretName, "replaced")), 0600))
	if e = f.cleaned(); !errors.Is(e, ErrSetting) {
		t.Error("cleaned with another value", e)
	}
	must(t, os.WriteFile(mark, was, 0600))
	if j, e := f.r.Start(f.binding); e != nil || j.Exec != "unverified" || len(f.lines("launches")) != 1 {
		t.Fatal(e, j)
	}
	f.noSecret()
	must(t, f.cleaned())
}

// cleaned sweeps again while some process has a part of a copy open. On a busy machine
// one was seen for a moment after the last file had been closed, and a Sweep leaves
// the copy to the next one then.
func (f *fixture) cleaned() (e error) {
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if e = f.r.Sweep(); !errors.Is(e, jobs.ErrUnverified) {
			break
		}
		f.Log(e)
	}
	return e
}

// A program that starts elsewhere in the core shares every open file for a
// moment. That must not look like another core that cleans the same copy.
func TestSweepWhileStarting(t *testing.T) {
	t.Parallel()
	f := setup(t, `echo "$`+secretName+`" >scripts/kept.py; agent edit_pipeline`)
	j, _ := f.start()
	mark := f.ws + "/" + folder(j.ID) + "/" + credentialFile
	must(t, os.WriteFile(mark, []byte(marked(j.ID, secretName, "replaced")), 0600))
	done := make(chan struct{})
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					exec.Command("/usr/bin/true").Run()
				}
			}
		})
	}
	quiet, reached := 0, 0
	for range 100 {
		switch e := f.r.Sweep(); {
		case e == nil:
			quiet++
		case errors.Is(e, ErrSetting):
			reached++
		default:
			t.Log(e) // it could not tell who uses the copy, and said so
		}
	}
	close(done)
	group.Wait()
	if quiet > 0 || reached < 50 {
		t.Fatal("sweeps that did nothing and said nothing:", quiet, "that read the mark:", reached)
	}
	must(t, os.Remove(mark))
}

// Nothing in a copy changes while anyone has a part of it open, or when that is
// not known. The mark brings the next attempt back.
func TestCleaningWaits(t *testing.T) {
	rounds(t, []string{"idle", "open", "reading", "hidden", "unknown"}, func(f *fixture, mode string) {
		t, how := f.T, mode
		if mode == "unknown" {
			how = "reading"
			f.r.holders = func(string) (int, int, error) { return 0, 0, errors.New("no list") }
		}
		os.Remove(f.tools + "/child")
		must(t, os.WriteFile(f.tools+"/session.py", []byte(session), 0600))
		f.body(`echo "$` + secretName + `" >scripts/kept.py
echo "$` + secretName + `" >scripts/closed.py; chmod 000 scripts/closed.py
mkdir scripts/shut; echo "$` + secretName + `" >scripts/shut/a.py
/usr/bin/python3 -I "$T/session.py" "$T/child" ` + how + `
while [ ! -s "$T/child" ]; do sleep 0.02; done
sleep 0.2; chmod 000 scripts/shut
agent edit_pipeline`)
		stopped := false
		stop := func() {
			if stopped {
				return
			}
			stopped = true
			f.sweep("child")
			for _, pid := range f.lines("child") {
				for end := time.Now().Add(3 * time.Second); exec.Command("ps", "-p", pid).Run() == nil; time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("child still running", pid)
					}
				}
			}
		}
		defer stop()
		j, r := f.start()
		f.refused(j, r, "credential")
		if mode == "unknown" && !slices.Contains(r.codes(), "process_check_failed") || (mode == "idle" || mode == "open") != slices.Contains(r.codes(), "process_in_copy") {
			t.Error(r.codes())
		}
		dir, mark := f.ws+"/"+copyDir(j.ID)+"/scripts/", f.ws+"/"+folder(j.ID)+"/"+credentialFile
		untouched := func(when string) {
			t.Helper()
			// Some volumes keep no modes, so there the file never was closed.
			closed := os.FileMode(0)
			if !keepsModes(t, f.ws) {
				closed = 0700
			}
			raw, e := os.ReadFile(dir + "kept.py")
			st, e2 := os.Lstat(dir + "closed.py")
			_, e3 := os.Lstat(mark)
			shut, e4 := os.Lstat(dir + "shut")
			if e = errors.Join(e, e2, e3, e4); e != nil || !strings.Contains(string(raw), secretValue) || st.Mode().Perm() != closed || shut.Mode().Perm() != closed {
				t.Fatal(when, e)
			}
		}
		untouched("at the end")
		// Other rounds in this workspace keep no mark, so the answer is about this one.
		if e := f.r.Sweep(); !errors.Is(e, jobs.ErrUnverified) {
			t.Error("swept while in use", e)
		}
		untouched("after a sweep")
		stop()
		f.r.holders = nil
		done := make(chan error, 2)
		for range 2 {
			go func() { done <- f.r.Sweep() }()
		}
		must(t, errors.Join(<-done, <-done))
		must(t, f.r.Sweep())
		for _, name := range []string{dir + "kept.py", dir + "closed.py", dir + "shut/a.py", mark} {
			if _, e := os.Lstat(name); !errors.Is(e, os.ErrNotExist) {
				t.Error("left behind", name, e)
			}
		}
		f.noSecret()
	})
}

// A new script can repeat a record key in its name and in its text.
func TestKeyInBoth(t *testing.T) {
	t.Parallel()
	f := setup(t, `echo "KEEP = 'c00650'" >scripts/c00650.py; agent edit_pipeline`)
	j, r := f.start()
	f.refused(j, r, "name_withheld")
	raw, e := f.s.Root.ReadFile(resultFile(j.ID))
	must(t, e)
	if strings.Contains(digests.ReplaceAllString(string(raw), "-"), "c00650") || !slices.Contains(r.Reasons, Reason{Code: "restricted_text", Path: "(withheld)"}) {
		t.Fatal(string(raw))
	}
}

// A key such as c00650 can turn up in a digest by chance.
var digests = regexp.MustCompile(`[0-9a-f]{32,}`)

// restricted lists the files that hold a record key, an account or an original
// sentence. The copy is the assistant's own workspace and is not searched.
func (f *fixture) restricted() (hits []string) {
	f.Helper()
	files := map[string]string{}
	for name, text := range readAll(f.T, f.ws) {
		files[name] = digests.ReplaceAllString(name+"\n"+text, "-")
	}
	n := 0
	for _, row := range strings.Split(readAll(f.T, study.source+"/data")["comments.csv"], "\n")[1:] {
		cells := strings.Split(row, ",")
		if len(cells) < 7 {
			continue
		}
		n++
		for name, text := range files {
			if strings.HasPrefix(name, "assist/") && strings.Contains(name, "/copy/") {
				continue
			}
			for _, value := range []string{cells[0], cells[5], cells[6]} {
				if strings.Contains(text, value) {
					hits = append(hits, name)
				}
			}
		}
	}
	if n != 980 || len(files) < 10 {
		f.Fatal("too little to search", n, len(files))
	}
	slices.Sort(hits)
	return slices.Compact(hits)
}

func (f *fixture) noSecret() {
	f.Helper()
	for name, text := range readAll(f.T, f.ws) {
		if strings.Contains(name+"\n"+text, secretValue) {
			f.Error("credential in", name)
		}
	}
	must(f.T, filepath.WalkDir(f.ws, func(name string, d fs.DirEntry, e error) error {
		if e == nil && d.Type()&fs.ModeSymlink != 0 {
			if to, err := os.Readlink(name); err != nil || strings.Contains(to, secretValue) {
				f.Error("credential in the target of", name, err)
			}
		}
		return e
	}))
}

func TestOnlyReferences(t *testing.T) {
	t.Parallel()
	f := setup(t, "true")
	for _, ref := range []egress.Reference{{Kind: "copy", Seed: "x"}, {Kind: "status", ID: "x"}, {Kind: "reply", ID: "x"}} {
		if _, _, e := f.r.Prepare("another", f.access, "seed", []egress.Reference{ref}); !errors.Is(e, egress.ErrRestricted) {
			t.Error(ref.Kind, e)
		}
	}
	// The digest of this request contains the key of a record by chance.
	request, key := "", regexp.MustCompile(`c00[1-8][0-9]{2}`)
	for n := 0; !key.MatchString(jobs.ID(request)); n++ {
		request = fmt.Sprint("templated-", n)
	}
	files, text, e := f.r.Prepare(request, f.access, "seed", []egress.Reference{{Kind: "template", ID: "system"}})
	if e != nil || files != f.binding.CopySHA256 || text == f.binding.InstructionSHA256 {
		t.Fatal(e)
	}
}

func keepsModes(t *testing.T, dir string) bool {
	t.Helper()
	name := dir + "/modes"
	must(t, os.WriteFile(name, nil, 0600))
	defer os.Remove(name)
	must(t, os.Chmod(name, 0))
	st, e := os.Lstat(name)
	must(t, e)
	return st.Mode().Perm() == 0
}

// What lsof leaves out is not taken for a copy without users.
func TestHolders(t *testing.T) {
	t.Parallel()
	dir, e := canonical(t.TempDir())
	must(t, e)
	if _, _, e = holders(dir + "/missing"); e == nil {
		t.Error("no such folder, but a list")
	}
	copied := dir + "/\u526f\u672c x"
	must(t, os.MkdirAll(copied+"/sub", 0700))
	must(t, os.MkdirAll(copied+"-other", 0700))
	want := func(when string, writers, users int) {
		t.Helper()
		// A child that another test starts has a copy of every open file until it
		// runs its own program. One user too many may go, one too few is wrong.
		for end := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
			w, u, e := holders(copied)
			if e == nil && w == writers && u == users {
				return
			}
			if e != nil || w < writers || u < users || time.Now().After(end) {
				t.Fatal(when, w, u, e)
			}
		}
	}
	must(t, os.WriteFile(copied+"/sub/f", nil, 0600))
	must(t, os.WriteFile(copied+"-other/f", nil, 0600))
	near, e := os.Open(copied + "-other/f")
	must(t, e)
	defer near.Close()
	want("nobody", 0, 0)
	f, e := os.Open(copied + "/sub/f")
	must(t, e)
	defer f.Close()
	want("reader", 0, 1)
	must(t, os.Chmod(copied+"/sub", 0))
	defer os.Chmod(copied+"/sub", 0700)
	want("reader in a closed folder", 0, 1)
	must(t, f.Close())
	want("closed folder", 0, 0)
}

// Only an assistant with the recorded id and start is ended after its core
// died. The id alone may belong to someone else by now.
func TestOrphan(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("/bin/sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, cmd.Start())
	pid := cmd.Process.Pid
	began, e := jobs.StartOf(pid)
	must(t, e)
	if time.Since(began).Abs() > time.Minute {
		t.Fatal(began)
	}
	work, e := os.OpenRoot(t.TempDir())
	must(t, e)
	defer work.Close()
	s := &jobs.Store{Root: work}
	gone := make(chan struct{})
	go func() { cmd.Wait(); close(gone) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-gone })
	name := func(pid int, at time.Time) string { return fmt.Sprintf("local-%d-%d", pid, at.UnixNano()) }
	for what, j := range map[string]jobs.Job{
		"another start":  {Kind: "assist", Exec: "unverified", Accepted: name(pid, began.Add(-time.Minute))},
		"a second later": {Kind: "assist", Exec: "unverified", Accepted: name(pid, began.Add(-time.Second))},
		"just before":    {Kind: "assist", Exec: "unverified", Accepted: name(pid, began.Add(time.Microsecond))},
		"still followed": {Kind: "assist", Exec: "started", Accepted: name(pid, began)},
		"another kind":   {Kind: "yuki", Exec: "unverified", Accepted: name(pid, began)},
		"no process":     {Kind: "assist", Exec: "unverified"},
	} {
		must(t, orphan(&j))
		if syscall.Kill(pid, 0) != nil {
			t.Fatal("ended", what)
		}
		if said := Leftover(s, &j); said != "" {
			t.Error("not ours", what, said)
		}
	}
	mine := &jobs.Job{ID: "job-mine", Kind: "assist", Exec: "unverified", Accepted: name(pid, began)}
	settled := *mine
	settled.Exec, settled.Outcome, settled.Resolution = "exited", "failed", &jobs.Resolution{Outcome: "failed"}
	if Leftover(s, mine) == "" || Leftover(s, &settled) == "" {
		t.Error("nobody is told that it still runs")
	}
	must(t, orphan(mine))
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
	if said := Leftover(s, mine); said != "" {
		t.Error("told after its end", said)
	}

	// The leader is gone and a child goes on. Nothing proves whose it is, so it
	// is left alone and reported.
	lone := exec.Command("/bin/sh", "-c", "sleep 60 >/dev/null 2>&1 & echo $!")
	lone.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	said, e := lone.Output()
	must(t, e)
	var child int
	fmt.Sscan(string(said), &child)
	t.Cleanup(func() { syscall.Kill(child, syscall.SIGKILL) })
	mine.Accepted = name(lone.Process.Pid, began)
	if e = orphan(mine); !errors.Is(e, jobs.ErrUnverified) || syscall.Kill(child, 0) != nil || Leftover(s, mine) == "" {
		t.Error("a group without its leader", e, Leftover(s, mine))
	}
}

// The leader ends at the first signal and its child does not. That child still
// spends, and no leader shows any more whose it is. It gets the second signal
// all the same: the leader was proven to be ours at the first one, and the id
// of a group is not given out again while a member is left.
func TestOrphanGroup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cmd := exec.Command("/bin/sh", "-c", `(trap 'echo asked >>"$1/asked"' TERM; echo up >"$1/up"; while :; do sleep 0.05; done) & wait`, "sh", dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, cmd.Start())
	pid := cmd.Process.Pid
	gone := make(chan struct{})
	go func() { cmd.Wait(); close(gone) }()
	t.Cleanup(func() { syscall.Kill(-pid, syscall.SIGKILL); <-gone })
	began, e := jobs.StartOf(pid)
	must(t, e)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, e := os.Stat(dir + "/up"); e == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no child")
		}
	}
	must(t, orphan(&jobs.Job{ID: "job-mine", Kind: "assist", Exec: "unverified", Accepted: fmt.Sprintf("local-%d-%d", pid, began.UnixNano())}))
	<-gone
	if _, e := os.Stat(dir + "/asked"); e != nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
		t.Fatal("not the case that is meant", e, cmd.ProcessState)
	}
	// A dead child that the system has not collected yet answers EPERM.
	for end := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		e := syscall.Kill(-pid, 0)
		if errors.Is(e, syscall.ESRCH) {
			return
		}
		if !errors.Is(e, syscall.EPERM) || time.Now().After(end) {
			t.Fatal("a child goes on", e)
		}
	}
}
