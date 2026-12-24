package night

import "slices"

// Carried is what an item brings from the batch before it. It holds evidence
// and never a class: the new batch judges again by its own conditions. Blocked
// is set while work of the earlier batch may still take effect.
type Carried struct {
	Item    string `json:"item"`
	From    string `json:"from"`
	Reads   []Unit `json:"reads"`
	Calls   int    `json:"calls"`
	Blocked string `json:"blocked"`
}

// content holds the parts of an item that its evidence depends on.
func (i Item) content() map[string]any {
	return map[string]any{
		"kind": i.Kind, "scope": i.Scope, "checks": i.Checks, "precision": i.Precision,
		"goal": i.Goal, "forbidden": i.Forbidden, "executor": i.Executor, "channel": i.Channel,
	}
}

// Carry decides for each item of next what it takes over from the batch of
// last. results and executions describe that batch; executions lists the states
// of all jobs of an item. The answer has no entry for an item that starts anew.
func Carry(last Plan, results map[string]Result, executions map[string][]string, next Plan) (map[string]Carried, error) {
	if last.ID != next.ID || last.Study != next.Study || last.Version >= next.Version {
		return nil, ErrState
	}
	out := map[string]Carried{}
	for _, i := range next.Items {
		old, ok := last.item(i.ID)
		if !ok {
			continue
		}
		r, known := results[i.ID]
		jobs, listed := executions[i.ID]
		if !known || !listed || r.Batch != last.Batch() || r.Item != i.ID {
			return nil, ErrState
		}
		c, e := carry(old, r, jobs, i)
		if e != nil {
			return nil, e
		}
		if c != nil {
			out[i.ID] = *c
		}
	}
	return out, nil
}

func carry(old Item, r Result, jobs []string, next Item) (*Carried, error) {
	blocked := ""
	for _, x := range jobs {
		switch {
		case !slices.Contains(executions, x):
			return nil, ErrState
		case x == "unverified":
			blocked = "prior_unverified"
		case x != "exited" && x != "abandoned" && blocked == "":
			blocked = "prior_running"
		}
	}
	if blocked != "" {
		return &Carried{Item: next.ID, Blocked: blocked}, nil
	}
	if !same(old.content(), next.content()) || !r.ended() {
		return nil, nil
	}
	c := &Carried{Item: next.ID, From: r.Batch, Calls: r.Calls + r.CarriedUse}
	for _, j := range r.Reads {
		c.Reads = append(c.Reads, j.Unit)
	}
	return c, nil
}
