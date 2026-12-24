package night

import (
	"slices"
	"time"
)

// The tools of each kind of item. No kind may ask for a formal run.
var tools = map[string][]string{
	"counterexample": {"describe_run", "describe_unit", "contrast", "note", "report"},
	"check":          {"describe_run", "describe_unit", "contrast", "note", "report", "preview"},
	"explore":        {"describe_run", "describe_unit", "contrast", "note", "report", "preview", "propose"},
}

// request_run is here only so that a plan can name it as forbidden.
var actionOf = map[string]string{
	"describe_run": "read_summary", "contrast": "read_summary", "describe_unit": "read_excerpt",
	"note": "night_note", "report": "night_report", "preview": "preview", "propose": "propose",
	"request_run": "run_derived",
}

// reading lists the actions that need a unit to read. Night work needs one for
// every action that is not in unread.
var (
	reading = []string{"read_summary", "read_excerpt"}
	unread  = []string{"model_call", "background", "night_note", "night_report", "propose"}
)

// levels lists what may leave the computer, from least to most.
var levels = []string{"none", "summary", "excerpt", "full"}

// Tools returns what the model may call for an item.
func Tools(i Item) []string {
	return slices.DeleteFunc(slices.Clone(tools[i.Kind]), func(t string) bool { return slices.Contains(i.Forbidden, t) })
}

// Actions returns the granted actions of an item in alphabetical order.
func Actions(i Item) []string {
	out := []string{"background", "model_call"}
	for _, t := range Tools(i) {
		out = append(out, actionOf[t])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Binding marks grants and work of one item in one version of a plan.
type Binding struct {
	PlanID  string `json:"plan_id"`
	Version int    `json:"version"`
	Item    string `json:"item"`
}

// Grant is one permission that confirming a plan has to write. Without Night it
// describes an ordinary grant.
type Grant struct {
	ID       string    `json:"id"`
	Night    *Binding  `json:"night"`
	Action   string    `json:"action"`
	StartsAt time.Time `json:"starts_at"`
	Expires  time.Time `json:"expires_at"`
	Units    []Unit    `json:"units"`
	Channel  string    `json:"channel"`
	Devices  []string  `json:"devices"`
	Executor string    `json:"executor_fingerprint"`
	Limits   *Limits   `json:"limits"`
	Egress   string    `json:"egress"`
}

// Grants returns everything that confirming p allows. policy gives the level at
// which each channel may send data now. A channel that is not in it sends none.
func Grants(p Plan, policy map[string]string) []Grant {
	var out []Grant
	for _, i := range p.Items {
		for _, action := range Actions(i) {
			limits := i.Budget
			g := Grant{
				ID:     p.Batch() + "/" + i.ID + "/" + action,
				Night:  &Binding{p.ID, p.Version, i.ID},
				Action: action, StartsAt: p.Window.Start, Expires: p.Window.End,
				Units: copied(i.Scope.Units), Channel: i.Channel, Devices: slices.Clone(p.Devices), Executor: i.Executor,
				Egress: lower(p.Egress.Level, policy[i.Channel]),
			}
			if action == "model_call" {
				g.Limits = &limits
			}
			out = append(out, g)
		}
	}
	return out
}

// copied shares nothing with the plan, so that nobody can widen it through a grant.
func copied(units []Unit) []Unit {
	out := slices.Clone(units)
	for n, u := range out {
		if u.Selection != nil {
			s := *u.Selection
			out[n].Selection = &s
		}
	}
	return out
}

func lower(a, b string) string { return levels[max(0, min(level(a), level(b)))] }

func level(name string) int { return slices.Index(levels, name) }

// Work is one step that asks for permission. State is the state of the plan
// version it belongs to. Unit is nil only when the step reads nothing.
type Work struct {
	Night    *Binding  `json:"night"`
	Action   string    `json:"action"`
	State    string    `json:"state"`
	At       time.Time `json:"at"`
	Unit     *Unit     `json:"unit"`
	Channel  string    `json:"channel"`
	Device   string    `json:"device"`
	Executor string    `json:"executor"`
	Egress   string    `json:"egress"`
}

// Refusals names every condition under which grants do not cover w. The grants
// belong together: all of one item, or one ordinary grant. Night work matches
// only grants with its own mark, and other work never matches a night grant. The
// plan limits night work as well, so a wider grant allows nothing that the
// researcher did not confirm.
func Refusals(p Plan, grants []Grant, w Work) []string {
	if len(grants) == 0 {
		return []string{"action"}
	}
	g, granted := grants[0], false
	if n := slices.IndexFunc(grants, func(g Grant) bool { return g.Action == w.Action }); n >= 0 {
		g, granted = grants[n], true
	}
	out := []string{}
	need := func(name string, ok bool) {
		if !ok {
			out = append(out, name)
		}
	}
	need("night", (g.Night == nil) == (w.Night == nil))
	within := func(list []Unit) bool {
		return slices.ContainsFunc(list, func(u Unit) bool { return u.Key() == w.Unit.Key() })
	}
	reachable := !slices.Contains(reading, w.Action)
	if w.Night != nil {
		reachable = slices.Contains(unread, w.Action)
	}
	if w.Unit != nil {
		reachable = within(g.Units)
	}
	// What the plan allows. For ordinary work it adds nothing to the grant.
	life := Span{g.StartsAt, g.Expires}
	channel, executor, devices, egress, window := w.Channel, w.Executor, g.Devices, g.Egress, life
	if n := w.Night; n != nil {
		// The grant, the work and the plan have to name the same.
		mark := *n
		if g.Night != nil {
			mark = *g.Night
		}
		i, planned := p.item(n.Item)
		need("plan_id", n.PlanID == p.ID && mark.PlanID == p.ID)
		need("version", n.Version == p.Version && mark.Version == p.Version)
		need("item", planned && mark.Item == n.Item)
		if planned && g.Night != nil {
			reachable = reachable && (w.Unit == nil || within(i.Scope.Units))
			granted = granted && slices.Contains(Actions(i), w.Action)
			channel, executor, devices, egress, window = i.Channel, i.Executor, p.Devices, p.Egress.Level, p.Window
		}
	}
	need("action", granted)
	need("state", w.State == "active")
	need("channel", (g.Channel == "" || g.Channel == w.Channel) && channel == w.Channel)
	need("executor", g.Executor == w.Executor && executor == w.Executor)
	need("device", slices.Contains(g.Devices, w.Device) && slices.Contains(devices, w.Device))
	need("unit", reachable)
	need("egress", between(int64(level(w.Egress)), 0, int64(min(level(g.Egress), level(egress)))))
	need("window", life.holds(w.At) && window.holds(w.At))
	return out
}
