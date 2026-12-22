package assist

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

const changeDir = "code_changes"

type codeChange struct {
	Job   string   `json:"job"`
	Files []Change `json:"files"`
	Diff  string   `json:"diff"`
}

func changeFile(id string) string { return changeDir + "/" + id + ".json" }

// changeID hashes the canonical JSON of the job and its files.
func changeID(job string, files []Change) (string, error) {
	raw, err := json.Marshal(map[string]any{"job": job, "files": files})
	if err != nil {
		return "", err
	}
	var sorted any
	if err = json.Unmarshal(raw, &sorted); err != nil {
		return "", err
	}
	if raw, err = json.Marshal(sorted); err != nil {
		return "", err
	}
	return "cc-" + digest(raw)[:32], nil
}

// record publishes the accepted scripts first and the JSON that names them
// last. Without the JSON the scripts mean nothing to a reader.
func (x *work) record() (string, error) {
	s, files := x.Store, x.result.Changes
	id, err := changeID(x.job.ID, files)
	if err != nil {
		return "", err
	}
	dir := changeDir + "/" + id + ".files"
	if err = s.Root.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	change := codeChange{Job: x.job.ID, Files: files}
	for _, f := range files {
		if err = publish(s.Root, dir, f.After, x.after[f.Path]); err != nil {
			return "", err
		}
		text, err := unified(f, x.base.bytes[f.Path], filepath.Join(s.Root.Name(), dir, f.After))
		if err != nil {
			return "", err
		}
		change.Diff += text
	}
	if err = errors.Join(syncDir(s.Root, dir), syncDir(s.Root, changeDir)); err != nil {
		return "", err
	}
	if err = s.Boundary("assist-content"); err != nil {
		return "", err
	}
	want, err := json.Marshal(change)
	if err != nil {
		return "", err
	}
	err = s.Locked(func() error { return s.CreateLocked(changeFile(id), change) })
	if err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	raw, err := s.Root.ReadFile(changeFile(id))
	if err != nil || !bytes.Equal(raw, want) {
		return "", errors.Join(jobs.ErrConflict, err)
	}
	if _, err = policy.ChangedObject(policy.Object{}, x.base.scripts, raw); err != nil {
		return "", err
	}
	return id, s.Boundary("assist-change")
}

// publish stores bytes under their own digest. Interrupted writes keep a
// temporary name. A damaged file under the final name is replaced.
func publish(root *os.Root, dir, sha string, data []byte) error {
	name := dir + "/" + sha
	if digest(data) != sha {
		return fs.ErrInvalid
	}
	if old, err := root.ReadFile(name); err == nil && digest(old) == sha {
		return nil
	}
	tmp := dir + "/.tmp-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

func syncDir(root *os.Root, dir string) error {
	f, err := root.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// unified runs the system diff on the archived bytes and the stored script.
func unified(c Change, before []byte, after string) (string, error) {
	from := "a/" + c.Path
	if c.Op == "add" {
		from = "/dev/null"
	}
	to := "b/" + c.Path
	cmd := exec.Command("/usr/bin/diff", "-a", "-u", "-L", from, "-L", to, "-", after)
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(before)
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return "", err
	}
	if len(out) == 0 { // a new empty file
		return "--- " + from + "\n+++ " + to + "\n", nil
	}
	return string(out), nil
}
