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
		folded[strings.ToLower(i.Path)]++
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
			if folded[strings.ToLower(name)] > 1 {
				refuse(name, "name_collision")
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
	if busy, err := holders(x.dir); err != nil {
		reasons = append(reasons, Reason{Code: "process_check_failed"})
	} else if busy > 0 {
		reasons = append(reasons, Reason{Code: "process_in_copy", Detail: fmt.Sprint(busy)})
	}
	second, err := x.list()
	if !p.gone() {
		return false, jobs.ErrUnverified
	}
	if err != nil || !slices.Equal(first, second) {
		reasons = append(reasons, Reason{Code: "still_changing"})
	}
	changes, forbidden := x.base.compare(x.before, second)
	reasons = append(reasons, forbidden...)
	if err = x.contents(changes, &reasons); err != nil {
		return false, err
	}
	for i, c := range changes {
		if x.withheld(c.Path) {
			changes[i].Path = "(withheld)"
			reasons = append(reasons, Reason{Code: "name_withheld"})
		}
	}
	for _, r := range reasons {
		if x.withheld(r.Path) {
			r.Path = "(withheld)"
		}
		x.result.Reasons = append(x.result.Reasons, r)
	}
	x.result.Changes = changes
	return len(reasons) == 0, nil
}

// contents reads each changed file once. The accepted bytes come from this
// reading, so a later write to the copy cannot alter them.
func (x *work) contents(changes []Change, reasons *[]Reason) error {
	root, err := x.Store.Root.OpenRoot(copyDir(x.job.ID))
	if err != nil {
		return err
	}
	defer root.Close()
	x.after = map[string][]byte{}
	for _, c := range changes {
		if c.After == "" {
			continue
		}
		refuse := func(code string) { *reasons = append(*reasons, Reason{Code: code, Path: c.Path}) }
		content := buffer{limit: maxScript}
		value := finder{value: []byte(x.secret)}
		sum, err := read(root, c.Path, io.MultiWriter(&content, &value))
		if value.Write([]byte("\n" + c.Path)); value.hit {
			// The value must not stay on disk, not even in the copy.
			refuse("credential")
			if err = root.Remove(c.Path); err != nil {
				return err
			}
			continue
		}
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
