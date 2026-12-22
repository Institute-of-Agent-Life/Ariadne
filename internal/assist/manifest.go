package assist

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

// Item describes one entry of the copy. Everything except plain metadata
// companions is listed, whatever its type.
type Item struct {
	Path   string
	Type   string // file, dir, linked, symlink, special or unreadable
	Mode   fs.FileMode
	Size   int64
	SHA256 string
}

type Change struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Before string `json:"before_sha256"`
	After  string `json:"after_sha256"`
	Kind   string `json:"kind"`
}

// Larger files are never code and would stall the listing.
const maxFile = 1 << 30
const maxScript = 4 << 20

var appleDouble = []byte{0x00, 0x05, 0x16, 0x07}

func scan(root *os.Root) ([]Item, error) {
	var items []Item
	present := map[string]bool{}
	meta := map[string]bool{}
	err := fs.WalkDir(root.FS(), ".", func(name string, _ fs.DirEntry, err error) error {
		if name == "." {
			return err
		}
		if err != nil {
			// The folder was listed on the way in. Its contents are unknown.
			for i := range items {
				if items[i].Path == name {
					items[i].Type = "unreadable"
				}
			}
			return fs.SkipDir
		}
		item, head, err := inspect(root, name)
		if err != nil {
			return err
		}
		present[name] = true
		meta[name] = item.Type == "file" && bytes.Equal(head, appleDouble)
		items = append(items, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	items = slices.DeleteFunc(items, func(i Item) bool {
		dir, file := path.Split(i.Path)
		owner, ok := strings.CutPrefix(file, "._")
		return ok && meta[i.Path] && present[dir+owner]
	})
	slices.SortFunc(items, func(a, b Item) int { return strings.Compare(a.Path, b.Path) })
	return items, nil
}

func inspect(root *os.Root, name string) (Item, []byte, error) {
	st, err := root.Lstat(name)
	if err != nil {
		return Item{}, nil, err
	}
	item := Item{Path: name, Mode: st.Mode().Perm() | st.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)}
	switch {
	case st.IsDir():
		item.Type = "dir"
		return item, nil, nil
	case st.Mode()&fs.ModeSymlink != 0:
		item.Type = "symlink"
		return item, nil, nil
	case !st.Mode().IsRegular():
		item.Type = "special"
		return item, nil, nil
	}
	item.Size = st.Size()
	item.Type = "file"
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || sys.Nlink != 1 {
		item.Type = "linked"
	}
	// The entry may be replaced after Lstat. Never follow or wait for it.
	head := buffer{limit: len(appleDouble)}
	sum, err := read(root, name, &head)
	if err != nil {
		item.Type = "unreadable"
		return item, nil, nil
	}
	item.SHA256 = sum
	return item, head.data, nil
}

// read hashes a regular file and copies it to w. It never waits on a FIFO.
func read(root *os.Root, name string, w io.Writer) (string, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > maxFile {
		return "", errors.Join(err, fs.ErrInvalid)
	}
	hash := sha256.New()
	if _, err = io.Copy(io.MultiWriter(hash, w), io.LimitReader(f, maxFile)); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// finder looks for a value that may cross two writes.
type finder struct {
	value, tail []byte
	hit         bool
}

func (f *finder) Write(b []byte) (int, error) {
	if len(f.value) > 0 && !f.hit {
		seen := append(f.tail, b...)
		f.hit = bytes.Contains(seen, f.value)
		f.tail = bytes.Clone(seen[max(0, len(seen)-len(f.value)+1):])
	}
	return len(b), nil
}

func (x *work) list() ([]Item, error) {
	root, err := x.Store.Root.OpenRoot(copyDir(x.job.ID))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return scan(root)
}

func isScript(name string) bool {
	return slices.Contains([]string{".py", ".R", ".do"}, path.Ext(name))
}

// beside reports whether a new script lies in or below a folder that already
// holds a registered script.
func (b base) beside(name string) bool {
	for script := range b.scripts {
		if dir := path.Dir(script); dir == "." || strings.HasPrefix(name, dir+"/") {
			return true
		}
	}
	return false
}

// compare lists every difference and the reasons that forbid it.
func (b base) compare(before, after []Item) ([]Change, []Reason) {
	old, now := map[string]Item{}, map[string]Item{}
	folded := map[string]int{}
	var names []string
	for _, i := range before {
		old[i.Path] = i
		names = append(names, i.Path)
	}
	for _, i := range after {
		now[i.Path] = i
		folded[fold(i.Path)]++
		names = append(names, i.Path)
	}
	slices.Sort(names)
	changes, reasons := []Change{}, []Reason{}
	refuse := func(name, code string) { reasons = append(reasons, Reason{Code: code, Path: name}) }
	var folders []string
	for _, name := range slices.Compact(names) {
		was, had := old[name]
		is, has := now[name]
		if has && !slices.Contains([]string{"file", "dir"}, is.Type) {
			refuse(name, is.Type)
		}
		if had && has && was == is {
			continue
		}
		c := Change{Path: name, Op: "modify", Before: was.SHA256, After: is.SHA256, Kind: "other"}
		role := b.roles[name]
		switch {
		case role == "script":
			c.Kind = "code"
		case role != "":
			c.Kind = "data"
		}
		switch {
		case !has:
			c.Op = "delete"
			refuse(name, "deleted")
		case !had:
			c.Op = "add"
			if is.Type == "dir" {
				folders = append(folders, name)
				continue
			}
			if is.Type == "file" && isScript(name) && !strings.HasPrefix(path.Base(name), "._") && b.beside(name) {
				c.Kind = "code"
			}
			if folded[fold(name)] > 1 {
				refuse(name, "name_collision")
			} else if b.reserved(name) {
				refuse(name, "reserved_name")
			}
		case was.Type != is.Type:
			c.Kind = "other"
			refuse(name, "type_changed")
		case was.SHA256 == is.SHA256:
			c.Kind = "other"
			refuse(name, "mode_only")
		}
		if !plain(name) {
			refuse(name, "unsafe_name")
		}
		if c.Op != "delete" && c.Kind != "code" {
			refuse(name, c.Kind)
		}
		if c.Kind == "code" && is.Size > maxScript {
			refuse(name, "too_large")
		}
		changes = append(changes, c)
	}
	// A new folder is part of the new scripts below it. Alone it is a change.
	for _, dir := range folders {
		if !slices.ContainsFunc(changes, func(c Change) bool {
			return c.Op == "add" && c.Kind == "code" && strings.HasPrefix(c.Path, dir+"/")
		}) {
			changes = append(changes, Change{Path: dir, Op: "add", Kind: "other"})
			refuse(dir, "other")
		}
	}
	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return changes, reasons
}

// collect lists what the assistant left behind once nothing can still write.
// It reports whether the whole change can be accepted.
func (x *work) collect(p *process) (bool, error) {
	if !p.gone() {
		return false, jobs.ErrUnverified
	}
	reasons := []Reason{}
	first, err := x.list()
	if err != nil {
		reasons = append(reasons, Reason{Code: "unreadable"})
	}
	// A process that left the group cannot be identified with certainty, so it
	// gets no signal. The change is refused instead.
	writers, users, err := x.inUse(x.dir)
	if err != nil {
		reasons = append(reasons, Reason{Code: "process_check_failed"})
	} else if writers > 0 {
		reasons = append(reasons, Reason{Code: "process_in_copy", Detail: fmt.Sprint(writers)})
	}
	free := err == nil && users == 0
	second, err := x.list()
	if !p.gone() {
		return false, jobs.ErrUnverified
	}
	if err != nil || !slices.Equal(first, second) {
		reasons = append(reasons, Reason{Code: "still_changing"})
	}
	found, err := x.clean(x.job.ID, x.secret, free)
	if err != nil {
		return false, err
	}
	for _, name := range found {
		reasons = append(reasons, Reason{Code: "credential", Path: name})
	}
	changes, forbidden := x.base.compare(x.before, second)
	reasons = append(reasons, forbidden...)
	if err = x.contents(changes, found, &reasons); err != nil {
		return false, err
	}
	for i, c := range changes {
		if x.withheld(c.Path) {
			changes[i].Path = "(withheld)"
			reasons = append(reasons, Reason{Code: "name_withheld"})
		}
	}
	for _, r := range reasons {
		x.reason(r.Code, r.Path, r.Detail)
	}
	x.result.Changes = changes
	return len(reasons) == 0, nil
}

const credentialFile = "credential"

// marked names the variable, and tells whether it still has the same value.
func marked(id, name, secret string) string { return name + " " + digest([]byte(id+"\n"+secret)) }

// inUse is the condition for changing anything in a copy: no users at all.
func (r *Runner) inUse(dir string) (writers, users int, err error) {
	if r.holders != nil {
		return r.holders(dir)
	}
	return holders(dir)
}

// clean lists every entry of a copy that holds the credential, whatever its
// type, and every one that cannot be searched. If nobody uses the copy, it also
// removes them and then the mark. Otherwise it changes nothing, and a later
// Sweep does the rest.
func (r *Runner) clean(id, secret string, free bool) ([]string, error) {
	if secret == "" {
		return nil, nil
	}
	root, err := r.Store.Root.OpenRoot(copyDir(id))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var found []string
	remove := func(name string, dir bool) error {
		found = append(found, name)
		if free {
			if err := root.RemoveAll(name); err != nil {
				return err
			}
		}
		if dir {
			return fs.SkipDir
		}
		return nil
	}
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if name == "." {
			return err
		}
		if err != nil { // a folder that cannot be listed
			return remove(name, true)
		}
		st, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if strings.Contains(path.Base(name), secret) {
			return remove(name, st.IsDir())
		}
		switch {
		case st.IsDir():
			if free && st.Mode().Perm()&0700 != 0700 {
				return root.Chmod(name, 0700)
			}
		case st.Mode()&fs.ModeSymlink != 0:
			if to, err := root.Readlink(name); err != nil || strings.Contains(to, secret) {
				return remove(name, false)
			}
		case st.Mode().IsRegular():
			if free && st.Mode().Perm()&0400 == 0 {
				if err = root.Chmod(name, 0600); err != nil {
					return err
				}
			}
			value := finder{value: []byte(secret)}
			if _, err = read(root, name, &value); err != nil || value.hit {
				return remove(name, false)
			}
		}
		return nil
	})
	if err != nil || !free {
		return found, err
	}
	if err = r.Store.Root.Remove(folder(id) + "/" + credentialFile); errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return found, err
}

// Sweep ends the assistants of a core that died and cleans the copies that it
// left behind. It leaves a copy alone while its job is open or a process still
// uses it.
func (r *Runner) Sweep() error {
	dirs, err := fs.ReadDir(r.Store.Root.FS(), "assist")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for _, d := range dirs {
		if j, e := r.Store.Get(d.Name()); e == nil {
			err = errors.Join(err, orphan(j))
		}
		if _, e := r.Store.Root.Lstat(folder(d.Name()) + "/" + credentialFile); e == nil {
			err = errors.Join(err, r.sweep(d.Name()))
		}
	}
	return err
}

// sweep holds the mark of one copy, so that two cores never clean it together.
func (r *Runner) sweep(id string) error {
	name := folder(id) + "/" + credentialFile
	f, err := r.Store.Root.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return ignore(err, fs.ErrNotExist) // someone else has finished
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return ignore(err, syscall.EWOULDBLOCK)
	}
	// A child that is just starting shares the open file, so closing it here may
	// not end the lock yet.
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	mark, err := r.Store.Root.ReadFile(name)
	if err != nil {
		return ignore(err, fs.ErrNotExist)
	}
	j, err := r.Store.Get(id)
	if err != nil || !j.Terminal() {
		return err
	}
	dir, err := canonical(r.Store.Root.Name() + "/" + copyDir(id))
	if err != nil {
		return err
	}
	if _, users, err := r.inUse(dir); err != nil || users > 0 {
		return errors.Join(err, jobs.ErrUnverified)
	}
	// A replaced value can no longer be searched for. The mark stays.
	variable, _, _ := strings.Cut(string(mark), " ")
	secret, err := Channel{Credential: variable}.secret()
	if err != nil {
		return err
	}
	if marked(id, variable, secret) != string(mark) {
		return ErrSetting
	}
	_, err = r.clean(id, secret, true)
	return err
}

func ignore(err, expected error) error {
	if errors.Is(err, expected) {
		return nil
	}
	return err
}

// contents reads each changed file once. The accepted bytes come from this
// reading, so a later write to the copy cannot alter them.
func (x *work) contents(changes []Change, removed []string, reasons *[]Reason) error {
	root, err := x.Store.Root.OpenRoot(copyDir(x.job.ID))
	if err != nil {
		return err
	}
	defer root.Close()
	x.after = map[string][]byte{}
	for _, c := range changes {
		if c.After == "" || slices.Contains(removed, c.Path) {
			continue
		}
		refuse := func(code string) { *reasons = append(*reasons, Reason{Code: code, Path: c.Path}) }
		content := buffer{limit: maxScript}
		sum, err := read(root, c.Path, &content)
		if err != nil || sum != c.After {
			refuse("still_changing")
			continue
		}
		if c.Kind != "code" || content.truncated {
			continue
		}
		raw := content.data
		if !utf8.Valid(raw) {
			refuse("not_utf8")
			continue
		}
		if x.withheld(string(raw)) {
			// The researcher reads the change locally, so it is kept. The mark
			// warns that it may not be sent to anyone else.
			x.reason("restricted_text", c.Path, "")
		}
		x.after[c.Path] = raw
	}
	return nil
}
