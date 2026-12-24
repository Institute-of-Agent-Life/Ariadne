package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

// Keep the position of enum arguments in the original argv, even if a
// preceding set loses entries. Only pairs owned by changed levers move.
func (b *baseData) arguments(p *Proposal) []string {
	argv := slices.Clone(b.manifest.Steps[0].Pipeline[b.commands.Stage])
	flags := map[string]bool{}
	var tail []string
	for _, c := range p.Changes {
		x := b.levers[c.Lever]
		switch x.Kind {
		case "enum":
			argv[x.Position] = x.Values[c.New].Argv.Word
		case scopeModel:
			word := x.Values[c.New].Argv.Word
			if _, at, _ := x.Setting(argv); at < 0 {
				tail = append(tail, x.Flag, word)
			} else if strings.Contains(argv[at], "=") {
				argv[at] = x.Flag + "=" + word
			} else {
				argv[at+1] = word
			}
		case "option":
			flags[x.Flag] = true
			if c.New != x.Default {
				tail = append(tail, x.Flag, c.New)
			}
		case "set":
			flags[x.Flag] = true
			for _, k := range ChangeSet(c).result() {
				tail = append(tail, x.Flag, k)
			}
		}
	}
	out := []string{}
	for i := 0; i < len(argv); i++ {
		if flag, _, width := flagValue(argv, i); i > 0 && flags[flag] {
			i += width - 1
			continue
		}
		out = append(out, argv[i])
	}
	return append(out, tail...)
}

func (b *baseData) derive(p *Proposal) (baseline.Manifest, map[string][]byte, error) {
	var m baseline.Manifest
	var decl lineage.Declaration
	if e := json.Unmarshal(encode(b.manifest), &m); e != nil {
		return m, nil, e
	}
	if e := json.Unmarshal(encode(b.decl), &decl); e != nil {
		return m, nil, e
	}
	m.Reference = baseline.Reference{Kind: "none"}
	m.Confirmation = nil
	m.Derivation = &baseline.Derivation{CodeChange: p.derived(), Proposal: p.ID, ContentSHA256: p.ContentSHA256, BaseRun: b.Run, BaseRunSHA256: b.RunSHA256, Changes: p.Changes, Mode: "run", Replace: p.replaced()}
	m.Steps[0].Pipeline[b.commands.Stage] = b.arguments(p)
	note := "；派生：" + string(encode(p.Changes))
	decl.Branch = lineage.Branch{ID: p.ID, Parent: &b.Branch, Label: p.Label, Purpose: p.Purpose}
	files := maps.Clone(b.files)
	if p.Code != nil {
		if p.change == nil {
			return m, nil, ErrStale
		}
		p.change.apply(&m, files)
		note = p.change.note(p.Code.ID)
		decl.Branch.Purpose += note
	}
	if p.Scope == scopeInputs {
		if e := p.overlay(&m, files); e != nil {
			return m, nil, e
		}
		note = p.inputNote()
	}
	m.Spec.Parameters += note
	for i, n := range decl.Flow.Nodes {
		if n.Kind == "cleaning" {
			decl.Flow.Nodes[i].Label += note
		}
	}
	rule := b.levers["dedupe"].Values[b.values["dedupe"]].Argv.Word
	restored := b.sets["restore"]
	for _, c := range p.Changes {
		l := b.levers[c.Lever]
		switch l.Kind {
		case "enum":
			v := l.Values[c.New]
			decl.Rules[v.Argv.Word] = *v.Rule
			rule = v.Argv.Word
		case "option":
			cols := decl.Levels["membership"].Columns
			for k := range l.Values[c.Old].MembershipColumns {
				delete(cols, k)
			}
			maps.Copy(cols, l.Values[c.New].MembershipColumns)
		case "set":
			if l.Rule != "" {
				decl.Rules[l.Rule] = *b.rule(l.Rule)
				restored = ChangeSet(c).result()
			}
			if c.Lever == "restore_record" {
				decl.Exceptions = slices.DeleteFunc(decl.Exceptions, func(e lineage.Exception) bool { return slices.Contains(c.Remove, e.Key) })
				for _, key := range c.Add {
					decl.Exceptions = append(decl.Exceptions, lineage.Exception{Key: key, Rule: b.member(key, "rule"), Decision: "kept", ReasonCode: "exception_restore", Note: p.Reason})
				}
			}
		}
	}
	// A cell may also change the counting rule. Bind each exception to
	// the rule the resulting argv applies in that unit, independent of change order.
	for i, x := range decl.Exceptions {
		if slices.Contains(restored, b.member(x.Key, "unit")) {
			decl.Exceptions[i].Rule = b.levers["restore"].Rule
		} else if rule != "" {
			decl.Exceptions[i].Rule = rule
		}
	}
	files[b.declarationFile] = encode(decl)
	if p.Scope == scopeModel {
		files[b.declarationFile] = relabeled(b.files[b.declarationFile], decl)
	}
	for i, f := range m.Files {
		if f.Path == b.declarationFile {
			m.Files[i].SHA256 = hash(files[f.Path])
		}
	}
	return m, files, nil
}

func manifestBytes(m baseline.Manifest) []byte {
	var data map[string]json.RawMessage
	if err := json.Unmarshal(encode(m), &data); err != nil {
		panic(err)
	}
	data["reference"] = json.RawMessage(`{"kind":"none"}`)
	return encode(data)
}
func (d *Dispatcher) ensure(p string, b []byte) error {
	if _, err := d.work.Lstat(p); errors.Is(err, os.ErrNotExist) {
		stage := "source"
		if path.Base(p) == "manifest.json" {
			stage = "source-manifest"
		}
		tmp := path.Join(path.Dir(p), ".tmp-"+token())
		if err = parents(d.work, tmp, true); err != nil {
			return err
		}
		f, err := d.work.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		err = d.httpStage(stage + "-created")
		if err == nil {
			_, err = f.Write(b[:len(b)/2])
		}
		if err == nil {
			err = d.httpStage(stage + "-writing")
		}
		if err == nil {
			_, err = f.Write(b[len(b)/2:])
		}
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			return err
		}
		if err = d.work.Rename(tmp, p); err != nil {
			return err
		}
		if err = syncDir(d.work, path.Dir(p)); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	got, e := readFile(d.work, p)
	if e != nil || !bytes.Equal(got, b) {
		return ErrStale
	}
	return nil
}

// Materialize only verified bytes. An existing copy must match byte for byte.
func (d *Dispatcher) source(p *Proposal, b *baseData) (baseline.Manifest, map[string][]byte, error) {
	m, files, e := b.derive(p)
	if e != nil {
		return m, nil, e
	}
	for name, data := range files {
		if e = d.ensure(path.Join(p.source(), name), data); e != nil {
			return m, nil, e
		}
	}
	e = d.ensure(p.source()+"/manifest.json", manifestBytes(m))
	return m, files, e
}
func (d *Dispatcher) runManifest(p *Proposal, b *baseData, bind Binding, by string) (string, string, error) {
	m, _, e := d.source(p, b)
	if e != nil {
		return "", "", e
	}
	root := filepath.Join(d.work.Name(), p.source())
	digest, e := baseline.Digest(filepath.Join(root, "manifest.json"))
	if e != nil {
		return "", "", e
	}
	m.Confirmation = &baseline.Confirmation{By: by, Digest: digest}
	x := m.Derivation
	x.Authorization = bind.Authorization
	x.Item = bind.Item
	x.RequestID = bind.RequestID
	x.SweepKey = bind.SweepKey
	x.Preview = bind.Preview
	raw := manifestBytes(m)
	name := "run-" + bind.RequestID + ".json"
	if e = d.ensure(p.source()+"/"+name, raw); e != nil {
		return "", "", e
	}
	return filepath.Join(root, name), hash(raw), nil
}
