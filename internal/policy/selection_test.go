package policy

import (
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestSelectionDigest(t *testing.T) {
	fp := digest([]byte("agent"))
	o := Object{Study: "t01", Synthetic: jobs.Synthetic, Selection: "sel-1", SelectionSHA256: digest([]byte("first"))}
	j := &jobs.Job{Binding: jobs.Binding{Executor: fp, GrantIDs: []string{"g"}, Kind: "tool_call", Tool: "describe_unit", PolicyVersion: 1}}
	p := Policy{Version: 1, Study: o.Study, Synthetic: o.Synthetic, Channels: map[string]Channel{"test": {Fingerprint: fp, Autonomy: "simulate", Egress: "excerpt"}}, Grants: []Grant{{ID: "g", Fingerprint: fp, ExpiresAt: time.Now().Add(time.Hour), Action: "read_excerpt", Object: o}}}
	for _, action := range []string{"read_excerpt", "preview"} {
		p.Grants[0].Action = action
		p.Grants[0].Object = o
		if _, e := p.Authorize(j, o, action); e != nil {
			t.Fatal(e)
		}
		for _, bad := range []string{"", digest([]byte("second"))} {
			p.Grants[0].Object.SelectionSHA256 = bad
			if _, e := p.Authorize(j, o, action); e == nil {
				t.Fatal(action, bad)
			}
		}
	}
	p.Grants[0].Action = "read_excerpt"
	for _, version := range []int{0, 1} {
		invalid := o
		invalid.SelectionVersion = version
		if version == 0 {
			invalid.SelectionSHA256 = ""
		}
		p.Grants[0].Object = invalid
		if _, e := p.Authorize(j, invalid, "read_excerpt"); e == nil {
			t.Fatal("unbound selection", version)
		}
	}
}
