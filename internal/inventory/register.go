package inventory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Inventory is one registration of a directory.
type Inventory struct {
	Label       string       `json:"label"`
	Files       []File       `json:"files"`
	Skipped     []Skipped    `json:"skipped"`
	AppleDouble int          `json:"apple_double"` // attribute files of macOS, not listed one by one
	Duplicates  [][]string   `json:"duplicates"`
	SameName    []SameName   `json:"same_name"`
	Missing     []Missing    `json:"missing"`
	Undecided   []Undecided  `json:"undecided"`
	Unchanged   bool         `json:"unchanged"` // both passes found the same
	Changes     []FileChange `json:"changes"`
	Lapsed      []string     `json:"lapsed"` // corrected files whose content is another one now
	By          refs.Actor   `json:"by"`
	At          time.Time    `json:"at"`
}

type File struct {
	Path       string      `json:"path"`
	Bytes      int64       `json:"bytes"`
	SHA256     string      `json:"sha256"` // empty when the file changed while it was read
	Class      Class       `json:"class"`
	ClassBasis string      `json:"class_basis"`
	Corrected  *Correction `json:"corrected"`
	Modified   time.Time   `json:"modified"`
}

// Correction is the class that the researcher gave instead of the first one.
type Correction struct {
	From  Class      `json:"from"`
	Basis string     `json:"basis"`
	By    refs.Actor `json:"by"`
	At    time.Time  `json:"at"`
}

// SameName lists files of one name and different content. They stay candidates
// until the researcher says which one counts.
type SameName struct {
	Name       string      `json:"name"`
	Files      []Namesake  `json:"files"`
	Status     string      `json:"status"` // candidate or designated
	Designated *Designated `json:"designated"`
}

type Namesake struct {
	Path       string      `json:"path"`
	SHA256     string      `json:"sha256"`
	Bytes      int64       `json:"bytes"`
	Lines      *int        `json:"lines"` // null for a file that is not text
	Header     string      `json:"header"`
	Difference *Difference `json:"difference"` // from the first file of the list
}

// Difference is the first line that is not the same. Its texts are empty when
// they are not UTF-8.
type Difference struct {
	Line  int    `json:"line"`
	First string `json:"first"`
	Here  string `json:"here"`
}

type Designated struct {
	Path string     `json:"path"`
	By   refs.Actor `json:"by"`
	At   time.Time  `json:"at"`
}

type Place struct {
	Script string `json:"script"`
	Line   int    `json:"line"`
}

// Missing is a path that scripts name and that is not in the directory.
type Missing struct {
	Path string  `json:"path"`
	In   []Place `json:"in"`
}

// Undecided is a place where a script reads something that cannot be told.
type Undecided struct {
	Place
	Reason string `json:"reason"`
}

// FileChange is something that was not the same in the second pass.
type FileChange struct {
	Path string `json:"path"`
	What string `json:"what"` // added, removed, changed, reading when it changed under the hand, or apple_double for their number
}

// Registration asks for a new inventory, or for a new version of one.
type Registration struct {
	Head
	Label string `json:"label"`
}

// Register reads a directory twice and stores what it holds. dir is not part of
// what is stored, nor of any error.
func (s *Store) Register(ctx context.Context, study refs.Study, by refs.Actor, r Registration, dir string) (refs.Object, error) {
	var x Inventory
	return s.put(study, by, r.Head, "inventory", r, dir, func() (err error) {
		x, err = s.scan(ctx, r.Label, dir)
		return err
	}, func(tx *refs.Tx) (covered, error) {
		old, err := base[Inventory](&tx.View, "inventory", r.Head)
		if err != nil {
			return nil, err
		}
		x.keep(old)
		x.Label, x.By, x.At = r.Label, tx.By(), tx.At()
		return x, nil
	})
}

// Inventory reads the newest version of a registration.
func (s *Store) Inventory(study refs.Study, id string) (refs.Ref, Inventory, error) {
	var o refs.Object
	err := s.Journal.Read(study, []refs.Lock{refs.Library}, func(v *refs.View) (err error) { o, err = v.Latest("inventory", id); return err })
	if err != nil {
		return refs.Ref{}, Inventory{}, err
	}
	x, err := refs.Read[Inventory](o)
	if err == nil {
		err = s.cleared(study, x)
	}
	if err != nil {
		return refs.Ref{}, Inventory{}, err
	}
	return o.Ref, x, nil
}

func (x Inventory) covers() (string, []Target) {
	out := []Target{}
	for _, f := range x.Files {
		out = append(out, Target{Path: f.Path, SHA256: f.SHA256})
	}
	return useInventory, out
}

// keep takes over what the researcher said about files that are still the same.
func (x *Inventory) keep(old Inventory) {
	// What changed between the two passes is not what the first one read.
	moved := map[string]bool{}
	for _, c := range x.Changes {
		moved[c.Path] = true
	}
	now := map[string]*File{}
	for i := range x.Files {
		now[x.Files[i].Path] = &x.Files[i]
	}
	for _, f := range old.Files {
		if f.Corrected == nil {
			continue
		}
		if to := now[f.Path]; to != nil && to.SHA256 == f.SHA256 && f.SHA256 != "" && !moved[f.Path] {
			to.Class, to.ClassBasis, to.Corrected = f.Class, f.ClassBasis, f.Corrected
		} else {
			x.Lapsed = append(x.Lapsed, f.Path)
		}
	}
	for _, g := range old.SameName {
		for i := range x.SameName {
			if to := &x.SameName[i]; g.Designated != nil && to.Name == g.Name && slices.EqualFunc(to.Files, g.Files, func(a, b Namesake) bool { return a.Path == b.Path && a.SHA256 == b.SHA256 && !moved[a.Path] }) {
				to.Status, to.Designated = g.Status, g.Designated
			}
		}
	}
}

// Corrections changes classes, or says which of several files of one name
// counts.
type Corrections struct {
	Head
	Classes   []Reclass `json:"classes"`
	Designate []string  `json:"designate"` // paths
}

type Reclass struct {
	Path  string `json:"path"`
	Class Class  `json:"class"`
	Basis string `json:"basis"`
}

// Correct makes a new version without reading the directory again.
func (s *Store) Correct(study refs.Study, by refs.Actor, r Corrections) (refs.Object, error) {
	if r.BaseVersion == 0 || len(r.Classes)+len(r.Designate) == 0 {
		return refs.Object{}, invalid("base_version")
	}
	return s.put(study, by, r.Head, "inventory", r, "", func() error { return nil }, func(tx *refs.Tx) (covered, error) {
		x, err := base[Inventory](&tx.View, "inventory", r.Head)
		if err != nil {
			return nil, err
		}
		for _, c := range r.Classes {
			i := slices.IndexFunc(x.Files, func(f File) bool { return f.Path == c.Path })
			if i < 0 || !c.Class.valid() || strings.TrimSpace(c.Basis) == "" || !clean(c.Basis) {
				return nil, invalid("classes")
			}
			f := &x.Files[i]
			f.Corrected = &Correction{f.Class, f.ClassBasis, tx.By(), tx.At()}
			f.Class, f.ClassBasis = c.Class, c.Basis
		}
		for _, p := range r.Designate {
			i := slices.IndexFunc(x.SameName, func(g SameName) bool {
				return slices.ContainsFunc(g.Files, func(f Namesake) bool { return f.Path == p })
			})
			if i < 0 {
				return nil, invalid("designate")
			}
			x.SameName[i].Status, x.SameName[i].Designated = "designated", &Designated{p, tx.By(), tx.At()}
		}
		x.By, x.At = tx.By(), tx.At()
		return x, nil
	})
}

// scan is one registration in the making.
type scan struct {
	*project
	files map[string]reading // without their first bytes
	class map[string]File
	uses  map[string][]use
	moves map[string]bool
	*walker

	base     map[string][]string // files by the lower case of their name
	compared int64               // bytes read to compare files of one name
	other    map[string]bool     // files that were not the same when they were compared
}

func (s *Store) scan(ctx context.Context, label, dir string) (Inventory, error) {
	p, err := s.open(dir)
	if err != nil {
		return Inventory{}, err
	}
	defer p.close()
	if !p.clean(label) {
		return Inventory{}, invalid("label")
	}
	first, err := p.pass(ctx, true)
	if err != nil {
		return Inventory{}, err
	}
	s.at("first")
	x := Inventory{Skipped: first.skipped, AppleDouble: first.double, Changes: []FileChange{}, Lapsed: []string{}}
	x.Missing, x.Undecided = first.references()
	for _, rel := range slices.Sorted(maps.Keys(first.files)) {
		f, r := first.class[rel], first.files[rel]
		f.Path, f.Bytes, f.Modified = rel, r.bytes, r.modified
		if r.steady {
			f.SHA256 = r.sha256
		}
		x.Files = append(x.Files, f)
	}
	if x.Files == nil {
		x.Files = []File{}
	}
	x.Duplicates = duplicates(x.Files)
	if x.SameName, err = first.namesakes(ctx, x.Files); err != nil {
		return Inventory{}, err
	}
	s.at("compared")
	second, err := p.pass(ctx, false)
	if err != nil {
		return Inventory{}, err
	}
	x.Changes = first.changes(second)
	x.Unchanged = len(x.Changes) == 0
	return x, nil
}

// pass reads every file once. The first pass also looks at their content.
func (p *project) pass(ctx context.Context, look bool) (*scan, error) {
	x := &scan{project: p, files: map[string]reading{}, class: map[string]File{}, uses: map[string][]use{}, moves: map[string]bool{}, other: map[string]bool{}}
	var named int
	var unreadable []string
	w, err := p.walk(ctx, func(d *os.Root, name, rel string, info os.FileInfo) error {
		keep, lang := headBytes, language(name)
		if !look {
			keep = 0
		} else if lang != "" {
			keep = scriptMax
		}
		var r reading
		f, err := openSame(d, name, info)
		if err == nil {
			r, err = digest(ctx, f, keep)
			f.Close()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			unreadable = append(unreadable, rel)
			return nil
		}
		if look {
			x.look(rel, lang, r)
		}
		if named += len(x.uses[rel]); named > p.limits.entries {
			return &Limit{"脚本引用的路径过多", rel}
		}
		r.head = nil
		x.files[rel] = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, rel := range unreadable {
		w.skip(rel, "unreadable")
	}
	slices.SortFunc(w.skipped, func(a, b Skipped) int { return strings.Compare(a.Path, b.Path) })
	x.walker, x.base = w, map[string][]string{}
	for rel := range x.files {
		name := strings.ToLower(path.Base(rel))
		x.base[name] = append(x.base[name], rel)
	}
	if look {
		x.settle()
	}
	return x, nil
}

func (x *scan) look(rel, lang string, r reading) {
	class, basis := classify(rel, r)
	x.class[rel] = File{Class: class, ClassBasis: basis}
	switch {
	case class != Script:
	case lang == "" || !r.whole:
		x.uses[rel] = []use{{reason: "unsupported"}}
	default:
		x.uses[rel], x.moves[rel] = uses(lang, string(r.head))
	}
}

// settle classes data by what the scripts do with it.
func (x *scan) settle() {
	x.follow()
	reads, writes := map[string]string{}, map[string]string{}
	for _, script := range slices.Sorted(maps.Keys(x.uses)) {
		for _, u := range x.uses[script] {
			if at, _ := x.find(script, u); at != "" && u.writes {
				writes[at] = script
			} else if at != "" {
				reads[at] = script
			}
		}
	}
	for rel, f := range x.class {
		if f.ClassBasis != noData {
			continue
		}
		if by := writes[rel]; by != "" {
			f.Class, f.ClassBasis = Derived, "脚本 "+by+" 写出"
		} else if by := reads[rel]; by != "" {
			f.Class, f.ClassBasis = Raw, "脚本 "+by+" 读取，没有找到写出它的脚本"
		}
		x.class[rel] = f
	}
}

// follow marks the scripts that run where another script has moved to.
func (x *scan) follow() {
	for next := slices.Collect(maps.Keys(x.moves)); len(next) > 0; {
		script := next[0]
		if next = next[1:]; !x.moves[script] {
			continue
		}
		for _, u := range x.uses[script] {
			if at, _ := x.find(script, u); at != "" && x.class[at].Class == Script && !x.moves[at] {
				x.moves[at], next = true, append(next, at)
			}
		}
	}
}

// find looks for a path from the folder of the script upwards, because it is not
// recorded where the script was run. A path that is not found gets no name, and
// a reason unless it is missing.
func (x *scan) find(script string, u use) (string, string) {
	if u.reason != "" {
		return "", u.reason
	}
	for from := path.Dir(script); ; from = path.Dir(from) {
		at := path.Join(from, u.path)
		if _, ok := x.files[at]; ok || x.folders[at] {
			return at, ""
		}
		if x.shut(at) {
			return "", "skipped"
		}
		if from == "." {
			break
		}
	}
	if at := path.Join(path.Dir(script), u.path); at == ".." || strings.HasPrefix(at, "../") {
		return "", "outside"
	}
	for _, at := range x.base[strings.ToLower(path.Base(u.path))] {
		if x.moves[script] || strings.HasSuffix(strings.ToLower("/"+at), strings.ToLower("/"+u.path)) {
			return "", "elsewhere" // another folder or another spelling
		}
	}
	if x.moves[script] {
		return "", "workdir" // the script chose a folder that is not known
	}
	return "", ""
}

func (x *scan) references() ([]Missing, []Undecided) {
	missing, undecided := []Missing{}, []Undecided{}
	at := map[string]int{}
	for _, script := range slices.Sorted(maps.Keys(x.uses)) {
		for _, u := range x.uses[script] {
			if u.writes {
				continue
			}
			found, reason := x.find(script, u)
			place := Place{script, u.line}
			if reason != "" {
				undecided = append(undecided, Undecided{place, reason})
			}
			if found != "" || reason != "" {
				continue
			}
			i, ok := at[u.path]
			if !ok {
				i, at[u.path] = len(missing), len(missing)
				missing = append(missing, Missing{Path: u.path})
			}
			missing[i].In = append(missing[i].In, place)
		}
	}
	slices.SortFunc(missing, func(a, b Missing) int { return strings.Compare(a.Path, b.Path) })
	return missing, undecided
}

func duplicates(files []File) [][]string {
	by, order := map[string][]string{}, []string{}
	for _, f := range files {
		if f.SHA256 == "" {
			continue
		}
		if by[f.SHA256] == nil {
			order = append(order, f.SHA256)
		}
		by[f.SHA256] = append(by[f.SHA256], f.Path)
	}
	out := [][]string{}
	for _, sum := range order {
		if len(by[sum]) > 1 {
			out = append(out, by[sum])
		}
	}
	return out
}

// namesakes compares the files of one name with the first of them.
func (x *scan) namesakes(ctx context.Context, files []File) ([]SameName, error) {
	by := map[string][]File{}
	for _, f := range files {
		by[path.Base(f.Path)] = append(by[path.Base(f.Path)], f)
	}
	out := []SameName{}
	for _, name := range slices.Sorted(maps.Keys(by)) {
		group := by[name]
		if !slices.ContainsFunc(group, func(f File) bool { return f.SHA256 != group[0].SHA256 || f.SHA256 == "" }) || len(group) == 1 {
			continue
		}
		g := SameName{Name: name, Status: "candidate"}
		first := &original{path: group[0].Path}
		for _, f := range group {
			n := Namesake{Path: f.Path, SHA256: f.SHA256, Bytes: f.Bytes}
			if err := x.compare(ctx, &n, first); err != nil {
				return nil, err
			}
			g.Files = append(g.Files, n)
		}
		out = append(out, g)
	}
	return out, nil
}

const blockBytes = headBytes

// original is the first file of a name. It is read once, and the digests of its
// blocks stand for it from then on.
type original struct {
	path string
	text bool
	sums [][sha256.Size]byte
}

// compare fills in what the lines of a file show. All of a file is read again, so
// that what is shown comes from the content that has the registered digest. When
// it does not, nothing is shown and the file counts as changed.
func (x *scan) compare(ctx context.Context, n *Namesake, first *original) error {
	text, head, s := true, "", &search{sums: first.sums, line: 1, at: -1}
	err := x.again(ctx, n.Path, func(i int, b []byte) {
		if i == 0 {
			text = bytes.IndexByte(b, 0) < 0
			top, _, _ := bytes.Cut(b, []byte{'\n'})
			head = x.excerpt(top)
		}
		if n.Path == first.path {
			first.sums = append(first.sums, sha256.Sum256(b))
		} else if text && first.text {
			s.see(i, b)
		}
	})
	if err != nil {
		return x.differs(ctx, n.Path)
	}
	if n.Path == first.path {
		first.text = text
	} else if x.other[first.path] {
		return nil
	} else if text && first.text {
		if n.Difference, err = x.difference(ctx, s, first); err != nil {
			return x.differs(ctx, first.path)
		}
	}
	if text {
		lines := x.files[n.Path].lines
		n.Lines, n.Header = &lines, head
	}
	return nil
}

func (x *scan) differs(ctx context.Context, rel string) error {
	x.other[rel] = true
	return ctx.Err()
}

// again reads a file once more, block by block, and fails when that is not the
// content that was registered.
func (x *scan) again(ctx context.Context, rel string, see func(int, []byte)) error {
	f, err := x.reach(rel, false)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	for i := 0; ; i++ {
		b, err := x.block(ctx, f, i)
		if err != nil {
			return err
		}
		if len(b) > 0 {
			sum.Write(b)
			see(i, b)
		}
		if len(b) < blockBytes {
			break
		}
	}
	if r := x.files[rel]; !r.steady || fmt.Sprintf("%x", sum.Sum(nil)) != r.sha256 {
		return ErrMoving
	}
	return nil
}

func (x *scan) block(ctx context.Context, f *os.File, i int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b := make([]byte, blockBytes)
	n, err := f.ReadAt(b, int64(i)*blockBytes)
	x.compared += int64(n)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return b[:n], nil
}

// search finds the first block that is not the one of the original. It knows the
// line that this block begins in.
type search struct {
	sums  [][sha256.Size]byte
	seen  int
	line  int
	start []byte // of that line, from the blocks before
	at    int    // the block that differs, or -1
	here  []byte // that block and the next
}

func (s *search) see(i int, b []byte) {
	s.seen = i + 1
	switch {
	case s.at >= 0 && i == s.at+1:
		s.here = append(s.here, b...)
	case s.at >= 0:
	case i >= len(s.sums) || sha256.Sum256(b) != s.sums[i]:
		s.at, s.here = i, bytes.Clone(b)
	default:
		if k := bytes.LastIndexByte(b, '\n'); k >= 0 {
			s.line += bytes.Count(b, []byte{'\n'})
			s.start, b = nil, b[k+1:]
		}
		if len(s.start) < blockBytes {
			s.start = append(s.start, b...)
		}
	}
}

// difference shows the first line that is not the same.
func (x *scan) difference(ctx context.Context, s *search, first *original) (*Difference, error) {
	if s.at < 0 {
		if s.at = s.seen; s.at >= len(s.sums) {
			return nil, nil
		}
	}
	f, err := x.reach(first.path, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var there []byte
	for i := s.at; i < min(s.at+2, len(s.sums)); i++ {
		b, err := x.block(ctx, f, i)
		if err != nil {
			return nil, err
		}
		if sha256.Sum256(b) != s.sums[i] {
			return nil, ErrMoving
		}
		there = append(there, b...)
	}
	same := 0
	for same < min(len(there), len(s.here)) && there[same] == s.here[same] {
		same++
	}
	from := bytes.LastIndexByte(there[:same], '\n') + 1
	if from > 0 {
		s.start = nil
	}
	line := func(b []byte) string {
		b, _, _ = bytes.Cut(b[from:], []byte{'\n'})
		return x.excerpt(slices.Concat(s.start, b))
	}
	return &Difference{s.line + bytes.Count(there[:same], []byte{'\n'}), line(there), line(s.here)}, nil
}

func (x *scan) changes(now *scan) []FileChange {
	out := []FileChange{}
	add := func(rel, what string) { out = append(out, FileChange{rel, what}) }
	for rel, f := range x.files {
		switch g, ok := now.files[rel]; {
		case !ok:
			add(rel, "removed")
		case !f.steady || !g.steady:
			add(rel, "reading")
		case !f.same(g):
			add(rel, "changed")
		}
	}
	for rel := range x.other {
		add(rel, "reading")
	}
	if x.double != now.double {
		add("", "apple_double")
	}
	for rel := range now.files {
		if _, ok := x.files[rel]; !ok {
			add(rel, "added")
		}
	}
	was := map[Skipped]bool{}
	for _, k := range x.skipped {
		was[k] = true
	}
	for _, k := range now.skipped {
		if !was[k] {
			add(k.Path, "changed")
		}
		delete(was, k)
	}
	for k := range was {
		add(k.Path, "changed")
	}
	for rel := range x.folders {
		if !now.folders[rel] {
			add(rel, "removed")
		}
	}
	for rel := range now.folders {
		if !x.folders[rel] {
			add(rel, "added")
		}
	}
	slices.SortFunc(out, func(a, b FileChange) int { return strings.Compare(a.Path+"\x00"+a.What, b.Path+"\x00"+b.What) })
	return slices.Compact(out)
}
