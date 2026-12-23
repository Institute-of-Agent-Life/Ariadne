package versionfs

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
)

// A real study and a synthetic one can have the same identifier, so every path
// says which of the two it belongs to. An identifier has no @.
const (
	real      = "@real"
	synthetic = "@synthetic"
)

// StudyName is what the directory of a study is called.
func StudyName(id string, isSynthetic bool) string {
	if isSynthetic {
		return id + synthetic
	}
	return id + real
}

// ParseStudy reads such a name back.
func ParseStudy(name string) (id string, isSynthetic, ok bool) {
	id, isSynthetic = strings.CutSuffix(name, synthetic)
	if !isSynthetic {
		id, ok = strings.CutSuffix(name, real)
	}
	return id, isSynthetic, (ok || isSynthetic) && ID(id)
}

// Studies lists the directories of the studies in dir. Nobody can tell whose a
// directory is that does not say which kind of study it is for, as those from
// before the two were kept apart. A dir that is not there has no studies. The
// others are what else belongs in it.
func Studies(r *os.Root, dir string, others ...string) ([]string, error) {
	names, e := Names(r, dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	out := names[:0]
	for _, name := range names {
		if _, _, ok := ParseStudy(name); ok {
			out = append(out, name)
		} else if !strings.HasPrefix(name, ".") && !slices.Contains(others, name) {
			return nil, fmt.Errorf("%w：目录 %s 没有标明真实还是合成", Damaged, path.Join(dir, name))
		}
	}
	return out, nil
}
