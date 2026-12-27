package baseline

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Registered is an archived run as its record and its receipt describe it. A file
// of it is only compared when it is read, so this tells about a run that lacks some
// of its files as well. Whoever goes by what the files say uses OpenVerified.
type Registered struct {
	a      *archive
	Record Record
}

// OpenRegistered takes no lock and changes nothing. It refuses the runs of a
// simulation. Close it after use.
func OpenRegistered(dir string) (*Registered, error) {
	base, id := filepath.Split(filepath.Clean(dir))
	parent, err := os.OpenRoot(filepath.Clean(base))
	if err != nil {
		return nil, err
	}
	a := &archive{parent: parent}
	if err = a.registered(id); err == nil {
		err = a.checkMark()
	}
	if err != nil {
		a.close()
		return nil, err
	}
	return &Registered{a, a.record}, nil
}

// registered is verify without a look at the files of the inventory. The receipt and
// the manifest are left to checkMark.
func (a *archive) registered(id string) error {
	var err error
	if a.root, err = a.parent.OpenRoot(id); err != nil {
		return err
	}
	if err = a.checkPublished(id); err != nil {
		return err
	}
	body, err := readRegular(a.root, "run.json")
	if err != nil {
		return err
	}
	r := &a.record
	if err = json.Unmarshal(body, r); err != nil {
		return err
	}
	if r.Schema != "ariadne.run/v1" || r.RunID != id {
		return errors.New("運行目錄名稱或記錄格式不符")
	}
	a.runHash = hashBytes(body)
	a.inventory = make(map[string]string, len(r.Inventory))
	for _, x := range r.Inventory {
		if a.inventory[x.Path] != "" || x.Path == "run.json" || x.Path == comparisonFile || x.Path == acceptanceFile || !hashPattern.MatchString(x.SHA256) {
			return fmt.Errorf("無效的清冊項目 %q", x.Path)
		}
		a.inventory[x.Path] = x.SHA256
	}
	return nil
}

func (r *Registered) RunSHA256() string { return r.a.runHash }
func (r *Registered) Close()            { r.a.close() }

// Evidence reads a file of the inventory and compares its digest.
func (r *Registered) Evidence(name string) ([]byte, error) { return r.a.evidence(name) }

// Beside lists what was added to the run after its inventory was made.
func (r *Registered) Beside() ([]Entry, error) {
	var out []Entry
	for _, name := range []string{comparisonFile, acceptanceFile} {
		b, there, err := r.a.optional(name, nil)
		if err != nil {
			return nil, err
		}
		if there {
			out = append(out, Entry{name, hashBytes(b)})
		}
		if of := r.a.receipts.accepted; name == acceptanceFile && of != "" && (!there || hashBytes(b) != of) {
			return nil, errAcceptance
		}
	}
	return out, nil
}
