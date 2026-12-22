package branch

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Conflicting requests never become executable again. Only their debit
// can be released, and only with an intact pre-start journal.
func (d *Dispatcher) checkConflict(j *jobs.Job) error {
	x, err := decodeRun(j)
	if err != nil {
		return err
	}
	if _, err = d.work.Lstat(x.use()); !errors.Is(err, os.ErrNotExist) {
		return jobs.ErrUnverified
	}
	data, err := readFile(d.work, "ledger/"+j.RequestID+".jsonl")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	b, last := parseStages(data, j.RequestID)
	if last != "registered" && last != "reserved" {
		return jobs.ErrUnverified
	}
	if _, err = d.work.Lstat(b.use()); !errors.Is(err, os.ErrNotExist) {
		return jobs.ErrUnverified
	}
	return nil
}

// Read each archived binding once per ledger snapshot. The slot remains
// held even if an interrupted writer also left a physical reservation.
type heldSlots map[string]Binding

func (d *Dispatcher) registrationConflicts(retired map[string]bool) (heldSlots, error) {
	files, err := list(d.work, "jobs/conflicts")
	if err != nil {
		return nil, err
	}
	held := heldSlots{}
	for _, file := range files {
		id, ok := strings.CutSuffix(file, ".json")
		if !ok || !strings.HasPrefix(id, "job-") || strings.Contains(id, ".") {
			continue
		}
		c, err := d.store().Conflict(id)
		if err != nil {
			return nil, err
		}
		j := &c.Registration
		if retired != nil {
			retired["requests/"+j.RequestID+".json"] = true
		}
		if c.Resolution != nil || j.Kind != "run" || j.Runs == "" || j.ReuseFrom != "" {
			continue
		}
		x, err := decodeRun(j)
		if err != nil {
			return nil, err
		}
		held[x.use()] = x.Binding
	}
	return held, nil
}

func (held heldSlots) count(b Binding, files []string) int {
	n := 0
	for path, x := range held {
		if x.Authorization == b.Authorization && x.Item == b.Item && x.SweepKey == b.SweepKey && !slices.Contains(files, strings.TrimPrefix(path, b.uses()+"/")) {
			n++
		}
	}
	return n
}
