//go:build ignore

// Local synthetic integration driver. Only operate on a fresh fixture workspace.
package main

import (
	"encoding/json"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"os"
	"path/filepath"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}

func main() {
	root := os.Getenv("TMPDIR")
	runs, work := filepath.Join(root, "runs"), filepath.Join(root, "work")
	d, e := branch.Open(runs, work)
	must(e)
	defer d.Close()
	p, e := d.Proposal(os.Args[1])
	must(e)
	raw, e := os.ReadFile(filepath.Join(runs, p.Base.Run, "manifest.json"))
	must(e)
	var m struct {
		Synthetic bool
		Study     string
	}
	must(json.Unmarshal(raw, &m))
	if !m.Synthetic || m.Study != "合成產品使用量有何變化？" || p.Scope != "cell" || p.CreatedBy != "synthetic-fixture" {
		panic("synthetic fixture only")
	}
	versions, e := d.PreviewVersions(p.ID)
	must(e)
	items, e := d.AuthorizationItems([]branch.Item{{Proposal: p.ID, Version: versions[len(versions)-1]}}, 1)
	must(e)
	a, e := d.Authorize("synthetic-fixture", "synthetic S01", items, 1)
	must(e)
	must(json.NewEncoder(os.Stdout).Encode(a))
}
