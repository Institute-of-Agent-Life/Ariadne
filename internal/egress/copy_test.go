package egress

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCopies(t *testing.T) {
	c := fixture(t)
	s := workspace(t)
	rows := c.data["data/comments.csv"]
	if len(rows) != 981 {
		t.Fatal(len(rows))
	}
	full := selectText(t, s, c, pick{"c00001", 0, len([]rune(rows[1][6]))})
	grant(t, s, c, full, 0)
	if _, e := c.Stage(s, "assistant", full, []Reference{{Kind: "copy", Seed: "seed"}}); e != nil {
		t.Fatal(e)
	}
	var copies []map[string]string
	must(t, json.Unmarshal(read(t, s, content("assistant")), &copies))
	for k, source := range c.data {
		got, e := csv.NewReader(strings.NewReader(copies[0][k])).ReadAll()
		must(t, e)
		if len(got) != len(source) || strings.Join(got[0], ",") != strings.Join(source[0], ",") {
			t.Fatal(k)
		}
		if strings.HasSuffix(k, "comments.csv") && (got[1][6] != rows[1][6] || got[1][7] != rows[1][7] || got[1][0] == rows[1][0] || got[1][5] == rows[1][5] || got[1][1] == rows[1][1] || got[2][6] == rows[2][6]) {
			t.Fatal("assistant field isolation")
		}
	}
	for path, b := range c.scripts {
		if copies[0][path] != b {
			t.Fatal(path)
		}
	}
	a := selectText(t, s, c, pick{"c00001", 2, 4})
	grant(t, s, c, a, 0)
	for _, level := range []Access{summary, a} {
		for _, seed := range []string{"7", "test", "seed"} {
			t.Run(level.Level+"-"+seed, func(t *testing.T) {
				ref := []Reference{{Kind: "copy", Seed: seed}}
				id := level.Level + "-" + seed
				_, e := c.Stage(s, id, level, ref)
				must(t, e)
				var got []map[string]string
				must(t, json.Unmarshal(read(t, s, content(id)), &got))
				file := "data/comments.csv"
				table, e := csv.NewReader(strings.NewReader(got[0][file])).ReadAll()
				must(t, e)
				if len(table) != 981 {
					t.Fatal(len(table))
				}
				matches := 0
				for i, r := range rows[1:] {
					if table[i+1][7] == r[7] {
						matches++
					}
				}
				t.Logf("label agreement %d/980", matches)
				if matches < 400 || matches > 580 {
					t.Fatal("dependent labels")
				}
				if level.Level == "excerpt" && (table[1][6] != "我就" || table[1][7] != rows[1][7]) {
					t.Fatal(table[1])
				}
				if strings.Contains(got[0][file], "没问我就把内容改") {
					t.Fatal("outside selection")
				}
				sel := selection{}
				if level.Level == "excerpt" {
					sel, e = c.selection(s, level.Selection)
					must(t, e)
				}
				old := rows[2][7]
				rows[2][7] = "1"
				changed, e := c.copy(sel, seed, false)
				rows[2][7] = old
				must(t, e)
				if changed[file] != got[0][file] {
					t.Fatal("unselected label affects copy")
				}
				if seed == "seed" {
					dir := t.TempDir()
					for k, b := range got[0] {
						must(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(k)), 0700))
						must(t, os.WriteFile(filepath.Join(dir, k), []byte(b), 0600))
					}
					cmd := exec.Command("/usr/bin/python3", "scripts/pipeline.py", "text")
					cmd.Dir = dir
					out, e := cmd.CombinedOutput()
					if e != nil || !bytes.Contains(out, []byte("END MODEL")) {
						t.Fatalf("%v %s", e, out)
					}
					t.Log(strings.Split(string(out), "\n")[0])
				}
			})
		}
	}
}

func TestKeyBoundaries(t *testing.T) {
	for _, id := range []string{"--", "12", "xy"} {
		c := Catalog{fields: fields, data: map[string][][]string{"data": {{"comment_id", "text"}, {id, "word"}}}}
		if c.Log([]byte("2012 xxyz")) == "" || c.Log(fmt.Appendf(nil, "use %s now", id)) != "" {
			t.Fatal(id)
		}
	}
}

func TestSyntheticFormats(t *testing.T) {
	rows := [][]string{{"id", "text", "label", "i", "d", "ym", "ymd", "group"}, {"a", "甲", "0", "1", "1.20", "2025-02", "2025-02-01", "group1"}, {"b", "乙", "1", "2", "2.50", "2025-02", "2025-02-02", "group1"}, {"c", "丙", "0", "", "3.60", "2025-03", "2025-02-03", "group2"}}
	c := Catalog{fields: Fields{"id", "account", "text", "label", []string{"group"}}, data: map[string][][]string{"a": rows, "b": rows}}
	f, e := c.copy(selection{}, "seed", false)
	must(t, e)
	parse := func(name string) [][]string {
		a, e := csv.NewReader(strings.NewReader(f[name])).ReadAll()
		must(t, e)
		return a
	}
	a, b := parse("a"), parse("b")
	missing := 0
	for i, row := range a[1:] {
		if row[0] != b[i+1][0] || row[7] != b[i+1][7] || row[4] == b[i+1][4] {
			t.Fatal("key relationships", row)
		}
		if row[3] == "" {
			missing++
		}
		for pos, pattern := range map[int]string{2: `^[01]$`, 3: `^[0-9]*$`, 4: `^[0-9]+\.[0-9]{2}$`, 5: `^[0-9]{4}-[0-9]{2}$`, 6: `^[0-9]{4}-[0-9]{2}-[0-9]{2}$`} {
			if !regexp.MustCompile(pattern).MatchString(row[pos]) {
				t.Fatal(row[pos])
			}
		}
	}
	if missing != 1 || a[1][7] != a[2][7] || a[1][7] == a[3][7] {
		t.Fatal(a)
	}
}
