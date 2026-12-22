package versionfs

import (
	"errors"
	"os"
	"path"
	"regexp"
)

var (
	versionName = regexp.MustCompile(`^v[1-9][0-9]*\.json$`)
	versionTemp = regexp.MustCompile(`^\.tmp-v[1-9][0-9]*\.json$`)
	copyName    = regexp.MustCompile(`^[1-9][0-9]*\.json$`)
	copyTemp    = regexp.MustCompile(`^\.tmp-[1-9][0-9]*\.json$`)
)

// Cleanup collects only regular temporary files. Callers hold the writer
// lock from inspection through Apply, including any intervening checks.
type Cleanup []string

func (c Cleanup) Apply(r *os.Root) error {
	for _, file := range c {
		if err := Remove(r, file); err != nil {
			return err
		}
	}
	return nil
}

func (c *Cleanup) inspect(r *os.Root, dir string, accept func(string) bool, temporary func(string) bool, child string) error {
	names, err := Names(r, dir)
	if err != nil {
		return err
	}
	for _, name := range names {
		file := path.Join(dir, name)
		info, err := r.Lstat(file)
		if err != nil {
			return err
		}
		if name == child {
			if !info.IsDir() {
				return Damaged
			}
			if name == "conflicts" {
				if err := c.inspect(r, file, copyName.MatchString, copyTemp.MatchString, ""); err != nil {
					return err
				}
			}
			continue
		}
		if !regular(info) {
			return Damaged
		}
		if temporary(name) {
			*c = append(*c, file)
		} else if !accept(name) {
			return Damaged
		}
	}
	return nil
}

func (c *Cleanup) Session(r *os.Root, dir string) error {
	return c.inspect(r, dir, func(n string) bool {
		return n == "session.lock" || n == "activity.jsonl" || n == "pending.json" || n == "repair.json"
	}, func(n string) bool { return n == ".tmp-pending.json" || n == ".tmp-repair.json" }, "breakpoints")
}

// Tree visits the fixed hierarchy (one breakpoint or three note components).
// Only the requested histories and conflict sets need their contents read.
func (c *Cleanup) Tree(r *os.Root, dir string, levels int) error {
	i, err := r.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !i.IsDir() {
		return Damaged
	}
	if levels == 0 {
		return c.inspect(r, dir, versionName.MatchString, versionTemp.MatchString, "conflicts")
	}
	names, err := Names(r, dir)
	if err != nil {
		return err
	}
	for _, id := range names {
		if !ID(id) {
			return Damaged
		}
		if err = c.Tree(r, path.Join(dir, id), levels-1); err != nil {
			return err
		}
	}
	return nil
}

// Clean and CleanTree retain the single-operation entry points.
func Clean(r *os.Root, dir string) error {
	var c Cleanup
	var err error
	switch path.Base(dir) {
	case "conflicts":
		err = c.inspect(r, dir, copyName.MatchString, copyTemp.MatchString, "")
	default:
		if path.Base(path.Dir(dir)) == "sessions" {
			err = c.Session(r, dir)
		} else {
			err = c.Tree(r, dir, 0)
		}
	}
	if err != nil {
		return err
	}
	return c.Apply(r)
}

func CleanTree(r *os.Root, dir string, levels int) error {
	var c Cleanup
	if err := c.Tree(r, dir, levels); err != nil {
		return err
	}
	return c.Apply(r)
}
