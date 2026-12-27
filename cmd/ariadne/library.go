package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

var libraryActions = map[string]action{
	"import":     importAction,
	"passages":   listOr("library/passages"),
	"claims":     listOr("library/claims"),
	"adopt":      onOne("library/claims", "adopt", study.post),
	"search":     listOr("library/searches"),
	"status":     statusAction,
	"impact":     impactAction,
	"alignments": listOr("library/alignments"),
	"reviews":    listOr("library/reviews"),
}

// importAction stores the original and what the researcher states about it.
func importAction(flags *flag.FlagSet) func(study) (any, error) {
	file := flags.String("file", "", "原文文件：PDF、HTML 或纯文本")
	in := flags.String("in", "", "题目、作者、版本等的 JSON 文件")
	return func(s study) (any, error) {
		q, e := s.body(*in)
		if e != nil {
			return nil, e
		}
		data, e := os.ReadFile(*file)
		if e != nil {
			return nil, e
		}
		kind := map[string]string{".pdf": "pdf", ".html": "html", ".htm": "html"}[strings.ToLower(filepath.Ext(*file))]
		if kind == "" {
			kind = "text"
		}
		q["file"] = map[string]any{"sha256": fmt.Sprintf("%x", sha256.Sum256(data)), "kind": kind}
		var asked library.SourceRequest
		if e = s.reads(q, &asked); e == nil {
			e = s.Library.CheckSource(s.Study, asked)
		}
		if e == nil {
			_, e = s.Library.AddFile(s.Study, refs.Researcher(), data)
		}
		if e != nil {
			return nil, e
		}
		return s.post("library/sources", q)
	}
}

// statusAction records a correction or a withdrawal, or lists the sources with
// what became of them.
func statusAction(flags *flag.FlagSet) func(study) (any, error) {
	id := flags.String("id", "", "文献编号")
	version := flags.String("version", "", "列出这一版；登记时是你核对过的那一版，不是最新版就不登记")
	in := flags.String("in", "", "状态、理由与受影响部分的 JSON 文件；不给则列出")
	return func(s study) (any, error) {
		if *in == "" {
			return s.get("library/sources", "id", *id, "version", *version)
		}
		q, e := s.body(*in)
		if e != nil {
			return nil, e
		}
		if q["target"] == nil && *version != "" {
			o, e := s.object("source", *id, *version)
			if e != nil {
				return nil, e
			}
			q["target"] = o.Ref
		}
		return s.post("library/sources/"+*id+"/status", q)
	}
}

// impactAction lists what rests on something in the library. It changes nothing.
func impactAction(flags *flag.FlagSet) func(study) (any, error) {
	kind := flags.String("kind", "passage", "passage 或 claim")
	id := flags.String("id", "", "段落或主张的编号")
	version := flags.String("version", "", "段落或主张的版本，默认最新")
	return func(s study) (any, error) {
		if *kind != "passage" && *kind != "claim" {
			return nil, refs.ErrKind
		}
		o, e := s.object(*kind, *id, *version)
		if e != nil {
			return nil, e
		}
		uses, e := s.Models.Uses(s.Study, []refs.Ref{o.Ref})
		return map[string]any{"ref": o.Ref, "uses": uses}, e
	}
}
