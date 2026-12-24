package serve

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"sort"
	"strings"
	"syscall"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

var (
	errConflict    = errors.New("选区内容冲突")
	errUnconfirmed = errors.New("选区已写入但未确认持久")
	errDamaged     = errors.New("选区文件损坏或结构不符")
)

type store struct {
	root, work, runs *os.Root
	beforeRename     func(tmp, id string)
	syncParent       func() error
}

func child(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("需要真实目录")
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	current, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, current) {
		dir.Close()
		return nil, errors.New("目录已被替换")
	}
	return dir, nil
}

func openStore(work, runs *os.Root) (*store, error) {
	if err := checkRoots(runs, work); err != nil {
		return nil, err
	}
	if err := work.Mkdir("selections", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	root, err := child(work, "selections")
	if err != nil {
		return nil, err
	}
	return &store{root: root, work: work, runs: runs, syncParent: func() error { return syncDirectory(root) }}, nil
}

func (s *store) checkLocation() error {
	if err := checkRoots(s.runs, s.work); err != nil {
		return err
	}
	current, err := s.work.Lstat("selections")
	if err != nil {
		return err
	}
	pinned, err := s.root.Stat(".")
	if err != nil || !current.IsDir() || !os.SameFile(current, pinned) {
		return errors.New("选区目录已移动或被替换")
	}
	return nil
}

func syncDirectory(dir *os.Root) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

const selectionFile = "selection.json"

func (s *store) read(id string) (*selection, error) {
	saved, _, err := s.load(id)
	return saved, err
}

// load also returns the bytes that a grant names by their digest.
func (s *store) load(id string) (*selection, []byte, error) {
	if !idPattern.MatchString(id) {
		return nil, nil, lineage.ErrNotFound
	}
	dir, err := child(s.root, id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, lineage.ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	f, err := dir.OpenFile(selectionFile, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, errDamaged
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, nil, errDamaged
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, err
	}
	var saved selection
	var says struct{ Synthetic *bool }
	if !decode(data, &saved) || !saved.valid(id) || json.Unmarshal(data, &says) != nil || says.Synthetic == nil {
		return nil, nil, errDamaged
	}
	return &saved, data, nil
}

func (s *store) list() ([]*selection, []damaged, error) {
	dirs, err := entries(s.root)
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name() < dirs[j].Name() })
	result := []*selection{}
	problems := []damaged{}
	for _, d := range dirs {
		id := d.Name()
		if strings.HasPrefix(id, ".tmp-") || !d.IsDir() && d.Type()&os.ModeSymlink == 0 && !idPattern.MatchString(id) {
			continue
		}
		if !idPattern.MatchString(id) {
			problems = append(problems, damaged{id, "选区目录名称无效"})
			continue
		}
		saved, err := s.read(id)
		if err != nil {
			problems = append(problems, damaged{id, "选区文件无法读取、结构损坏或编号不符"})
			continue
		}
		result = append(result, saved)
	}
	return result, problems, nil
}

func writeSelection(dir *os.Root, data []byte) error {
	f, err := dir.OpenFile(selectionFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return syncDirectory(dir)
}

func (s *store) confirm(saved *selection, code int) (*selection, int, error) {
	if err := s.checkLocation(); err != nil {
		return nil, 0, err
	}
	if err := s.syncParent(); err != nil {
		return nil, 0, errUnconfirmed
	}
	return saved, code, nil
}

func (s *store) retry(in *selection) (*selection, int, error) {
	saved, err := s.read(in.ID)
	if err != nil {
		return nil, 0, errConflict
	}
	// Only the creation time differs on a replay of the same evidence.
	rebuilt := *in
	rebuilt.CreatedAt = saved.CreatedAt
	if !reflect.DeepEqual(*saved, rebuilt) {
		return nil, 0, errConflict
	}
	return s.confirm(saved, 200)
}

func (s *store) publish(in *selection) (*selection, int, error) {
	if _, err := s.root.Lstat(in.ID); err == nil {
		return s.retry(in)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, 0, err
	}
	data, err := json.Marshal(in)
	if err != nil {
		return nil, 0, err
	}
	var tmp string
	for {
		var nonce [8]byte
		rand.Read(nonce[:])
		tmp = ".tmp-" + in.ID + "-" + hex.EncodeToString(nonce[:])
		if err := s.checkLocation(); err != nil {
			return nil, 0, err
		}
		err = s.root.Mkdir(tmp, 0700)
		if !errors.Is(err, os.ErrExist) {
			break
		}
	}
	if err != nil {
		return nil, 0, err
	}
	dir, err := child(s.root, tmp)
	if err != nil {
		return nil, 0, err
	}
	if err = s.checkLocation(); err == nil {
		err = writeSelection(dir, data)
	}
	dir.Close()
	if err != nil {
		return nil, 0, err
	}
	if s.beforeRename != nil {
		s.beforeRename(tmp, in.ID)
	}
	if err := s.checkLocation(); err != nil {
		return nil, 0, err
	}
	// A concurrent winner publishes a nonempty directory. Never delete or
	// overwrite it, or clean up a leftover temporary directory on failure.
	if err = s.root.Rename(tmp, in.ID); err != nil {
		if errors.Is(err, os.ErrExist) || errors.Is(err, syscall.ENOTEMPTY) {
			return s.retry(in)
		}
		return nil, 0, err
	}
	return s.confirm(in, 201)
}
