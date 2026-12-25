package serve

import (
	"errors"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

var newsRoutes = []route{{"GET", "changes", (*visit).changes}}

// happening is one event since the researcher was last here. Open says that it still
// waits for them now.
type happening struct {
	hintView
	Open bool `json:"open"`
}

// changes lists what happened after an event. Which one that is, the leave event of
// the scene says; reading does not move it.
func (c *visit) changes() (any, error) {
	q := c.r.URL.Query()
	s, e := c.studyAsked(q.Get("study"))
	if e != nil {
		return nil, e
	}
	after, e := strconv.ParseInt(q.Get("after_seq"), 10, 64)
	if e != nil || after < 0 {
		return nil, lineage.ErrBadRequest
	}
	list, last, e := c.entries()
	if after > last {
		return nil, errors.Join(e, record.ErrDamaged) // the journal had more when the researcher left
	}
	for len(list) > 0 && list[0].Seq <= after {
		list = list[1:]
	}
	list, bad := c.of(s, list)
	bad = errors.Join(e, bad)
	out := []happening{}
	for _, x := range list {
		v := happening{hintView: hintView{entry: x}}
		switch x.Kind {
		case "hint":
			v.hintView = c.hint(x)
		case "pending", "unverified":
			open, bad := c.stillOpen(x)
			v.Open, v.Damaged = open, bad != nil
		}
		out = append(out, v)
	}
	all := map[string]any{"study": s, "after_seq": after, "last_seq": last, "changes": out}
	if bad != nil {
		all["changes_error"] = describe(bad) // the list may lack some
	}
	return all, nil
}

func (d *desk) stillOpen(x entry) (bool, error) {
	j, e := d.s.Get(x.Job)
	if e != nil {
		return false, e
	}
	if x.Kind == "unverified" {
		return j.Exec == "unverified", nil
	}
	if x.Work == "tool_call" {
		return d.Wanted(j)
	}
	return !j.Terminal() && j.Waiting == x.Waiting, nil
}
