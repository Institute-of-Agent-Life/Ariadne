package main

import "flag"

// Only the researcher at the command line or the window decides about these. An
// assistant has no command.
var suggestionActions = map[string]action{
	"list":    suggestionList,
	"preview": onOne("suggestions", "preview", study.ask),
	"adopt":   onOne("suggestions", "adopt", study.post),
	"reject":  onOne("suggestions", "reject", study.post),
}

func suggestionList(*flag.FlagSet) func(study) (any, error) {
	return func(s study) (any, error) { return s.get("suggestions") }
}
