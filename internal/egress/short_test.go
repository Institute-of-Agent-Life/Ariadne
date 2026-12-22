package egress

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

func TestShortTexts(t *testing.T) {
	for _, v := range []string{"短", "短句", "短句甲", "短句甲乙"} {
		t.Run(v, func(t *testing.T) {
			tmp := t.TempDir()
			must(t, os.CopyFS(tmp+"/src", os.DirFS("../../examples/p02-three-maps")))
			id := archiveRun(t, tmp, "batch-2025-07", "没问我就把内容改了，想要自己选。", v)
			c, e := Open(tmp+"/runs", id, fields)
			must(t, e)
			for _, x := range []string{v, "a," + v + ",b", `{"text":"` + v + `"}`} {
				if c.inspect(selection{}, x, false) == nil {
					t.Error(x)
				}
			}
			if (c.inspect(selection{}, "看"+v+"好", false) == nil) != (len([]rune(v)) < 4) {
				t.Error("boundary", v)
			}
		})
	}
	tmp := t.TempDir()
	must(t, os.CopyFS(tmp+"/src", os.DirFS("../../examples/p02-three-maps")))
	const sentence = "没问我就把内容改了，想要自己选"
	id := archiveRun(t, tmp, "batch-2025-07", sentence+"。", sentence)
	c, e := Open(tmp+"/runs", id, fields)
	must(t, e)
	s := workspace(t)
	a := selectText(t, s, c, pick{"c00001", 0, len([]rune(sentence)) - 1})
	sel, e := c.selection(s, a.Selection)
	must(t, e)
	chars := []rune(normalize(sentence))
	if c.inspect(sel, string(chars[len(chars)-8:]), false) == nil {
		t.Error("crossed selection boundary")
	}
	must(t, c.inspect(sel, string(chars[:8]), false))
	must(t, c.text(sel, "這款选更新", false))
	for _, x := range []string{"选", "a,选,b", `{"s":"选"}`, `{"s":"\u9009"}`} {
		if c.inspect(sel, x, false) == nil {
			t.Error(x)
		}
	}
}

func TestCompanionReplay(t *testing.T) {
	c, s := fixture(t), workspace(t)
	r, e := c.Stage(s, "safe", summary, []Reference{template})
	must(t, e)
	path := content("safe")
	raw := read(t, s, path)
	if _, e = s.Root.Stat("egress/safe/._content.json"); os.IsNotExist(e) {
		must(t, s.Root.WriteFile("egress/safe/._content.json", []byte("extra"), 0600))
	}
	must(t, s.Recover())
	again, e := c.Stage(s, "safe", summary, []Reference{template})
	must(t, e)
	actual, e := readContent(s.Root, again)
	must(t, e)
	if !bytes.Equal(actual, raw) || again != r || hash(raw) != r.SHA256 {
		t.Fatal("changed")
	}
	if files, e := visibleFiles(s, "egress/safe"); e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
	must(t, s.Root.WriteFile("egress/safe/._x", nil, 0600))
	if files, e := visibleFiles(s, "egress/safe"); e != nil || len(files) != 2 {
		t.Fatal(files, e)
	}
}

func visibleFiles(s *jobs.Store, dir string) ([]string, error) {
	files, e := list(s.Root, dir)
	var names []string
	for _, f := range files {
		if original, ok := strings.CutPrefix(f.Name(), "._"); ok && original != "" {
			if _, err := s.Root.Lstat(dir + "/" + original); err == nil {
				continue
			}
		}
		names = append(names, f.Name())
	}
	return names, e
}
