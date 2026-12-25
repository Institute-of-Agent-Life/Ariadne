// Package trust says which archived runs a study may use as evidence. Whoever
// rests a claim on a run asks here, so that all of them go by the same rule.
package trust

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/specdiff"
)

var (
	// ErrUntrusted is for a run that is of the study and can be looked at, but
	// proves nothing: it failed, is not settled yet, or is in quarantine.
	ErrUntrusted = errors.New("运行不能作为证据")
	// ErrUnknown says that nobody can tell which study a run is of, or what it said.
	ErrUnknown = errors.New("无法确定运行的归属或内容")
)

// Run checks one run whose digest is known.
func Run(runs, workspace string, study refs.Study, run, sha256 string) error {
	v, err := Open(runs, workspace, study, run, sha256)
	if err == nil {
		v.Close()
	}
	return err
}

// Open is Run for a caller that goes on reading the very archive that was checked,
// and closes it.
func Open(runs, workspace string, study refs.Study, run, sha256 string) (*baseline.VerifiedRun, error) {
	if !fs.ID(run) {
		return nil, refs.ErrNotFound
	}
	if _, err := os.Lstat(filepath.Join(runs, run)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = refs.ErrNotFound
		}
		return nil, err
	}
	f := look(runs, workspace, study, run)
	err := f.Err
	switch {
	case err != nil:
	case !f.Mine:
		err = refs.ErrStudy
	case f.V.RunSHA256() != sha256:
		err = refs.ErrDigest
	}
	if err != nil {
		f.close()
		return nil, err
	}
	return f.V, nil
}

// Found is a run of the archive. Without an error it can be evidence of the study.
// With ErrUntrusted it is of the study all the same. Any other error leaves open
// whose it is or what it said, and V is nil when it cannot be read at all.
type Found struct {
	ID   string
	Mine bool
	V    *baseline.VerifiedRun
	Err  error
	// Ended is what the receipts say, also of a run that is lost. It is zero when
	// they do not say it, or not the same.
	Ended time.Time
}

func (f Found) close() {
	if f.V != nil {
		f.V.Close()
	}
}

// Each gives fn every run that is or could be of the study, by id. A run that the
// receipts name and the archive lost is among them, and one that was refused before
// it began is not. V is open during the call only.
func Each(runs, workspace string, study refs.Study, fn func(Found) error) error {
	ids, ended, err := known(runs)
	if err != nil {
		return err
	}
	for _, id := range ids {
		f := look(runs, workspace, study, id)
		f.Ended = ended[id]
		ran := f.V == nil || f.V.Record.Status != "refused"
		if ran && (f.Mine || f.Err != nil) {
			err = fn(f)
		}
		f.close()
		if err != nil {
			return err
		}
	}
	return nil
}

// look opens a run. One that is certainly of another study, or of a simulation, has
// neither an error nor Mine.
func look(runs, workspace string, study refs.Study, id string) Found {
	dir, unknown := filepath.Join(runs, id), Found{ID: id, Err: ErrUnknown}
	v, err := baseline.OpenVerified(dir)
	if err != nil {
		// Every reader but the one of simulations refuses their runs.
		if v, bad := baseline.OpenSimulated(dir); bad == nil {
			v.Close()
			return Found{ID: id}
		}
		return unknown
	}
	f := Found{ID: id, V: v}
	name, synthetic, err := lineage.Owner(dir)
	switch {
	case err == nil:
		f.Mine = refs.Study{ID: name, Synthetic: synthetic} == study
	case v.Record.Status == "refused" || v.Manifest.Synthetic == study.Synthetic:
		f.Err = ErrUnknown
	}
	if f.Mine {
		f.Err = sound(runs, workspace, v)
	}
	return f
}

// generations is more than anybody derives one run from another. It also ends the
// way up from a run that claims to come from itself.
const generations = 100

// sound also goes up to the runs that this one was derived from. Each of them can
// have been put in quarantine since.
func sound(runs, workspace string, v *baseline.VerifiedRun) error {
	if err := proven(runs, workspace, v); err != nil {
		return err
	}
	next := v.Record.Derivation
	for range generations {
		if next == nil {
			return nil
		}
		base, err := estmodel.Archive(runs, next.BaseRun)
		if err != nil {
			return fmt.Errorf("%w：基准运行 %s：%w", ErrUntrusted, next.BaseRun, err)
		}
		if err = proven(runs, workspace, base); err == nil && base.RunSHA256() != next.BaseRunSHA256 {
			err = refs.ErrDigest
		}
		base.Close()
		if err != nil {
			return fmt.Errorf("%w：基准运行 %s：%w", ErrUntrusted, next.BaseRun, err)
		}
		next = base.Record.Derivation
	}
	return fmt.Errorf("%w：派生层数过多", ErrUntrusted)
}

func proven(runs, workspace string, v *baseline.VerifiedRun) error {
	r := v.Record
	if r.Status != "succeeded" || len(r.EvidenceChanged)+len(r.OriginalsUnchanged) > 0 {
		return fmt.Errorf("%w：%s", ErrUntrusted, r.Status)
	}
	// This covers the quarantine too, also of a run that is not derived.
	if err := specdiff.VerifyDerived(runs, workspace, r.RunID); err != nil {
		return fmt.Errorf("%w：%w", ErrUntrusted, err)
	}
	return nil
}

// known lists the runs that are in the archive and those that its receipts name,
// and when these ended.
func known(runs string) ([]string, map[string]time.Time, error) {
	entries, err := os.ReadDir(runs)
	if err != nil {
		return nil, nil, err
	}
	out, ended := []string{}, map[string]time.Time{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	f, err := os.OpenFile(filepath.Join(runs, "RECEIPTS.jsonl"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil, nil // then no run of the archive can be verified
	}
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	for r := bufio.NewReader(f); ; {
		line, err := r.ReadBytes('\n')
		var x struct {
			Type      string          `json:"type"`
			RunID     string          `json:"run_id"`
			Status    string          `json:"status"`
			EndedAt   json.RawMessage `json:"ended_at"`
			Simulated json.RawMessage `json:"simulated"`
		}
		if json.Unmarshal(line, &x) == nil && x.Type == "run" && fs.ID(x.RunID) && x.Status != "refused" && len(x.Simulated) == 0 {
			out = append(out, x.RunID)
			var said string
			_ = json.Unmarshal(x.EndedAt, &said) // what is no time leaves the run on the list
			at, _ := time.Parse(time.RFC3339Nano, said)
			if was, ok := ended[x.RunID]; ok && !was.Equal(at) {
				at = time.Time{}
			}
			ended[x.RunID] = at
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
	}
	slices.Sort(out)
	return slices.Compact(out), ended, nil
}
