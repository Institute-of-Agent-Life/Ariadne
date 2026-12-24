package serve

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/agent"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// moments lists where an errand can be when something else happens. Nothing
// has started at the early ones. A moment within a step that holds the store
// lets the other act only come after that step.
var moments = map[string]struct {
	early, late, within []string
}{
	"helper": {
		[]string{"delegation-prepared", "delegation-confirmed", "external-delivery", "external-delivered", "assist-copied", "assist-ready", "assist-forked"},
		[]string{"assist-started", "assist-exited", "assist-content", "assist-change"},
		[]string{"registered", "issued", "intent-synced", "intent", "started-synced", "started", "exited"},
	},
	"yuki": {
		[]string{"delegation-prepared", "delegation-confirmed", "external-delivery", "external-delivered"},
		[]string{"posted"},
		[]string{"registered", "issued", "intent-synced", "intent", "started-synced", "started", "exited"},
	},
}

// Whatever happens at whichever moment, one request starts one piece of work at
// most, nothing starts after a stop, a takeover, a withdrawal or the end of the
// core, and the task says what is true.
func TestEveryMoment(t *testing.T) {
	t.Parallel()
	for channel, at := range moments {
		for _, point := range slices.Concat(at.early, at.late, at.within) {
			for _, event := range []string{"stop", "takeover", "revoke", "end", "kill", "settings", "resend"} {
				if event != "kill" && slices.Contains(at.within, point) {
					continue
				}
				t.Run(channel+" "+point+" "+event, func(t *testing.T) {
					t.Parallel()
					m := newMoment(t, channel, point)
					m.happens(event)
					m.verify(event, slices.Contains(at.early, point))
				})
			}
		}
	}
}

type moment struct {
	*lab
	channel, point string
	in             object
	task, job      string
	first          object     // the settings that were shown
	second         object     // the settings of somebody else
	strangers      func() int // what reached somebody else
	sum            atomic.Pointer[string]
	passed         atomic.Bool
	before         atomic.Bool // the event was over before the errand went on
}

func newMoment(t *testing.T, channel, point string) *moment {
	l := newLab(t)
	m := &moment{lab: l, channel: channel, point: point, in: l.want("moment", channel, "核對產品月的規則。"), task: errands + agent.Letters("moment"), job: jobs.ID("moment")}
	if channel == "yuki" {
		other := newService(t)
		m.first, m.second, m.strangers = l.remote(l.yuki.URL), l.remote(other.URL), other.posts
		return m
	}
	var dir string
	m.first, _ = l.helper("", "SYNTHETIC_ONE")
	m.second, dir = l.helper("second", "SYNTHETIC_TWO")
	m.strangers = func() int { return (&lab{tools: dir}).launches() }
	l.settings(channel, m.first)
	return m
}

func (m *moment) count() int { return m.yuki.posts() + m.launches() }

// pass runs do the first time that the errand is at the point.
func (m *moment) pass(do func()) {
	if m.point != "posted" {
		m.hook.Store(new(func(name string) error {
			if name == m.point && m.passed.CompareAndSwap(false, true) {
				do()
			}
			return nil
		}))
		return
	}
	m.yuki.mu.Lock()
	defer m.yuki.mu.Unlock()
	m.yuki.first = func(_ http.ResponseWriter, q *http.Request) bool {
		if q.URL.Path == "/client/v1/messages" && m.passed.CompareAndSwap(false, true) {
			do()
		}
		return false
	}
}

// begin shows and confirms the errand. It returns when the core has answered.
func (m *moment) begin() {
	m.Helper()
	done := make(chan struct{})
	go func() { defer close(done); m.confirm() }()
	select {
	case <-done:
	case <-time.After(patience):
		m.Fatal("no answer")
	}
}

// confirm shows the errand and confirms what was seen. Whoever saw it before
// may confirm it although it is not shown any more.
func (m *moment) confirm() {
	in := maps.Clone(m.in)
	var got labAnswer
	if code, raw := m.call("delegations", in); code == 200 && json.Unmarshal(raw, &got) == nil {
		m.sum.Store(&got.SHA256)
	}
	if sum := m.sum.Load(); sum != nil {
		in["content_sha256"] = *sum
		m.call("delegations", in)
	}
}

func (m *moment) happens(event string) {
	m.Helper()
	if event == "kill" {
		m.killed()
		return
	}
	over := make(chan struct{})
	m.pass(func() {
		go func() {
			defer close(over)
			switch event {
			case "stop":
				m.call("tasks/"+m.task+"/stop", stopping("enough"))
			case "takeover":
				m.call("tasks/"+m.task+"/takeover", object{"request_id": "take", "body": object{"by": "tester"}})
			case "revoke":
				m.publish(func(p *policy.Policy) { p.Grants = nil })
			case "end":
				m.desk.engine.halt()
			case "settings":
				m.settings(m.channel, m.second)
			case "resend":
				m.confirm()
			}
		}()
		select {
		case <-over:
			m.before.Store(true)
		case <-time.After(400 * time.Millisecond):
		}
	})
	m.begin()
	m.until("the errand at this point", m.passed.Load)
	<-over
	m.desk.engine.group.Wait()
}

// killed ends every goroutine that comes to a point from then on, as the end of
// the process would. What they hold is let go and nothing is put in order.
func (m *moment) killed() {
	m.Helper()
	gone := make(chan struct{})
	die := func(name string) error {
		if m.passed.Load() || name == m.point {
			if m.passed.CompareAndSwap(false, true) {
				close(gone)
			}
			runtime.Goexit()
		}
		return nil
	}
	if m.point == "posted" {
		m.pass(func() { m.hook.Store(&die); close(gone) })
	} else {
		m.hook.Store(&die)
	}
	go m.confirm()
	select {
	case <-gone:
	case <-time.After(patience):
		m.Fatal("the errand never came here")
	}
	m.desk.engine.close(soon(m.T, 0))
	m.before.Store(true)
}

// verify looks at once, again after the errand was sent and resumed in the next
// core while the event is still in force, and last when it is not any more.
func (m *moment) verify(event string, early bool) {
	m.Helper()
	held := early && m.before.Load()
	if early && !held && slices.Contains([]string{"stop", "takeover", "revoke", "end"}, event) {
		// The errand went on before the event was over. Whichever came first
		// decides: it never started, or it is as if the event came late.
		held = m.count() == 0
		early = held
	}
	if held && event != "settings" && event != "resend" && m.count() != 0 {
		m.Error("started all the same")
	}
	m.hook.Store(nil)
	m.restart()
	if event == "kill" {
		m.restart() // what the first one made of it has to last
	}
	_, e := m.desk.s.Get(m.job)
	recorded := e == nil
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		m.Fatal(e)
	}
	again := func() string {
		m.Helper()
		m.confirm()
		m.desk.engine.group.Wait()
		m.call("tasks/"+m.task+"/resume", stopping("go-"+fmt.Sprint(time.Now().UnixNano())))
		m.desk.engine.group.Wait()
		if m.strangers() != 0 {
			m.Error("somebody else got it")
		}
		return m.look(m.task).State.State
	}
	want, states := 1, []string{"completed"}
	switch {
	case held && (event == "stop" || event == "takeover" || event == "revoke"):
		want, states = 0, map[string][]string{"stop": {"stopped"}, "takeover": {"stopped", "blocked"}, "revoke": {"stopped", "blocked", "error"}}[event]
	case held && event == "settings" && m.point == "delegation-prepared":
		want, states = 0, []string{"idle"}
	case event == "settings" && m.channel == "yuki":
		// Nobody talks to a service under other settings than the confirmed ones.
		// Work that was not sent by then ends unsent.
		if want, states = m.count(), []string{"error"}; early && recorded {
			states = []string{"blocked"}
		}
		if (want == 0) != early {
			m.Error("it was sent", want, "times")
		}
	case held && (event == "end" || event == "kill") && recorded, event == "kill" && slices.Contains([]string{"registered", "issued", "intent-synced", "intent"}, m.point):
		want, states = 0, []string{"blocked", "stopped"}
	case event == "kill" && m.channel == "helper" && (m.point == "started" || m.point == "started-synced"):
		want, states = 0, []string{"unverified"} // it was let go, and nobody saw whether it went
	case event == "kill" && m.channel == "helper" && !early && m.point != "exited":
		states = []string{"unverified"}
		if m.point == "assist-started" {
			want = min(m.count(), 1) // the next core may have ended it first
		}
	case !early && event != "kill" && event != "settings" && event != "resend":
		states = []string{"completed", "stopped"}
		if m.channel == "helper" && m.point == "assist-started" && m.count() == 0 {
			want, states = 0, []string{"stopped"} // it was ended before it could do anything
		}
	}
	if s := again(); m.count() != want || !slices.Contains(states, s) {
		m.Error("in force:", m.count(), "times,", s, "- want", want, states)
	}
	if event == "settings" {
		m.settings(m.channel, m.first)
		if m.channel != "yuki" || !early || !recorded {
			want, states = 1, []string{"completed"}
		}
	}
	if event == "revoke" {
		m.publish(nil)
		if !recorded {
			want, states = 1, []string{"completed"} // confirmed, and permitted again
		}
	}
	if s := again(); m.count() != want || !slices.Contains(states, s) {
		m.Error("afterwards:", m.count(), "times,", s, "- want", want, states)
	}
	if given, _ := os.ReadFile(m.tools + "/given"); strings.Contains(string(given), os.Getenv("SYNTHETIC_TWO")) {
		m.Error("it got the credential of somebody else")
	}
	if event == "kill" && want == 0 && states[0] == "blocked" {
		// It provably never ran, so another request may do the same work.
		in := m.want("another", m.channel, "核對產品月的規則。")
		made := m.shown(in)
		m.ask("delegations", in, nil)
		m.reaches(made.Task, "completed")
		if m.count() != 1 {
			m.Error(m.count())
		}
	}
}
