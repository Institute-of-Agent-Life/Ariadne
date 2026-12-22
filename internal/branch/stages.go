package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"syscall"
)

// Each execution request (one per sweep key) owns an append-only journal.
// A failed append ends the attempt. Never append to a torn tail on restart.
type stageEntry struct {
	Binding
	Stage string `json:"stage"`
}

func (d *Dispatcher) appendStage(b Binding, stage string) error {
	name := "ledger/" + b.RequestID + ".jsonl"
	first := stage == "registered"
	if err := parents(d.work, name, first); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_APPEND | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if first {
		flags |= os.O_CREATE | os.O_EXCL
	} else if info, err := d.work.Lstat(name); err != nil || !info.Mode().IsRegular() {
		return ErrConflict
	}
	f, err := d.work.OpenFile(name, flags, 0600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return ErrConflict
	}
	_, err = f.Write(append(encode(stageEntry{b, stage}), '\n'))
	if err == nil && d.interrupt != nil && stage == "reserved" {
		err = d.interrupt("reserved-sync")
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if first {
		return errors.Join(syncDir(d.work, "ledger"), syncDir(d.work, "."))
	}
	return nil
}

// Only an intact prefix of the protocol with one unchanged binding can
// prove a request stopped before reservation. Retain any readable binding
// even when the last line was cut off.
func parseStages(raw []byte, id string) (Binding, string) {
	sequence := [...]string{"registered", "reserved", "started", "published"}
	var b Binding
	var last string
	for i := 0; len(raw) > 0; i++ {
		line, rest, complete := bytes.Cut(raw, []byte{'\n'})
		var entry stageEntry
		if json.Unmarshal(line, &entry) != nil || !entry.valid() || entry.RequestID != id || entry.Sweep != "" {
			return b, ""
		}
		if i == 0 {
			b = entry.Binding
		}
		if !complete || i >= len(sequence) || entry.Binding != b || !bytes.Equal(line, encode(entry)) || entry.Stage != sequence[i] {
			return b, ""
		}
		last = entry.Stage
		raw = rest
	}
	return b, last
}

func (l *ledger) indexStages(d *Dispatcher, retired map[string]bool) error {
	files, err := list(d.work, "ledger")
	if err != nil {
		return err
	}
	for _, file := range files {
		id, ok := strings.CutSuffix(file, ".jsonl")
		if !ok || !valid(id) {
			continue
		}
		reg := "requests/" + id + ".json"
		raw, err := readFile(d.work, "ledger/"+file)
		b, last := parseStages(raw, id)
		if err != nil || !b.valid() {
			l.blocked[reg] = true
			continue
		}
		l.stages[reg] = last
		// A journal can precede publication of the registration, or outlive
		// its retirement. Keep the id unavailable without claiming a later
		// attempt's slot. Any use, run or summary is indexed independently.
		if last == "registered" && !l.registrations[reg] && !l.blocked[reg] {
			retired[reg] = true
			continue
		}
		l.claim(b)
	}
	return nil
}
