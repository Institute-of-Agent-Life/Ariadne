package night

import "time"

// Carried is what an item brings from the batches before it. It holds evidence
// and never a class: the new batch judges again by its own conditions. Blocked
// is set while work of an earlier batch may still take effect. End is when the
// work that it takes over was done.
type Carried struct {
	Item    string    `json:"item"`
	From    string    `json:"from"`
	Reads   []Unit    `json:"reads"`
	Calls   int       `json:"calls"`
	End     time.Time `json:"end"`
	Blocked string    `json:"blocked"`
}

// content holds the parts of an item that its evidence depends on.
func (i Item) content() map[string]any {
	return map[string]any{
		"kind": i.Kind, "scope": i.Scope, "checks": i.Checks, "precision": i.Precision,
		"goal": i.Goal, "forbidden": i.Forbidden, "executor": i.Executor, "channel": i.Channel,
	}
}

// Past is one batch of an earlier version of a plan. Executions lists the states
// that all jobs of each item have now, and not only those of that night.
type Past struct {
	Plan       Plan
	Results    map[string]Result
	Executions map[string][]string
}

// Carry decides for each item of next what it takes over. past holds all batches
// of the plan, the oldest first: a version in between that did not have the item,
// or did not start it, hides nothing. The answer has no entry for an item that
// starts anew.
func Carry(past []Past, next Plan) (map[string]Carried, error) {
	version := 0
	for _, b := range past {
		if b.Plan.ID != next.ID || b.Plan.Study != next.Study || b.Plan.Version <= version || b.Plan.Version >= next.Version {
			return nil, ErrState
		}
		version = b.Plan.Version
	}
	out := map[string]Carried{}
	for _, i := range next.Items {
		c, e := carry(past, i)
		if e != nil {
			return nil, e
		}
		if c != nil {
			out[i.ID] = *c
		}
	}
	return out, nil
}

func carry(past []Past, next Item) (*Carried, error) {
	blocked, last := "", -1
	for n, b := range past {
		i, ok := b.Plan.item(next.ID)
		if !ok {
			continue
		}
		r, known := b.Results[next.ID]
		jobs, listed := b.Executions[next.ID]
		if !known || !listed || r.Batch != b.Plan.Batch() || r.Item != next.ID {
			return nil, ErrState
		}
		for _, x := range jobs {
			switch {
			case outcomes[x] == nil:
				return nil, ErrState
			case x == "unverified":
				blocked = "prior_unverified"
			case x != "exited" && x != "abandoned" && blocked == "":
				blocked = "prior_running"
			}
		}
		if r = b.Plan.result(i, b.Results); r.Dispatched() || r.ended() || r.Status == unreadable {
			last = n
		}
	}
	if blocked != "" {
		return &Carried{Item: next.ID, Blocked: blocked}, nil
	}
	if last < 0 {
		return nil, nil
	}
	old, _ := past[last].Plan.item(next.ID)
	r := past[last].Plan.result(old, past[last].Results)
	if !same(old.content(), next.content()) || !r.ended() {
		return nil, nil
	}
	c := &Carried{Item: next.ID, From: r.Batch, Calls: r.Calls + r.CarriedUse, End: r.End}
	for _, j := range r.Reads {
		c.Reads = append(c.Reads, j.Unit)
	}
	return c, nil
}
