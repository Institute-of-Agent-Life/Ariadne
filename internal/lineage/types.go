package lineage

type At struct {
	Level string `json:"level"`
	ID    string `json:"id"`
}
type Versions struct {
	RuleVersion  *string `json:"rule_version"`
	LabelVersion *string `json:"label_version"`
	Source       *string `json:"source"`
}
type Stop struct {
	At       At       `json:"at"`
	Level    string   `json:"level"`
	Reason   string   `json:"reason"`
	Keys     []string `json:"keys"`
	Versions Versions `json:"versions"`
	Detail   string   `json:"detail"`
}
type Conflict struct {
	Check  string   `json:"check"`
	Detail string   `json:"detail"`
	Keys   []string `json:"keys"`
}
type Counts struct {
	Members           int    `json:"members"`
	SourcesVerified   int    `json:"sources_verified"`
	Complete          bool   `json:"complete"`
	Accounts          *int   `json:"accounts"`
	Texts             *int   `json:"texts"`
	AccountsVerified  int    `json:"accounts_verified"`
	TextsVerified     int    `json:"texts_verified"`
	IndependentEvents string `json:"independent_events"`
}
type Group struct {
	Group          string  `json:"group"`
	Representative *string `json:"representative"`
	Status         string  `json:"status"`
	Counts
}
type Member struct {
	Key          string `json:"key"`
	Kept         bool   `json:"kept"`
	Participates *bool  `json:"participates"`
	Status       string `json:"status"`
	Stop         *Stop  `json:"stop"`
}
type Exclusion struct {
	Key        string `json:"key"`
	ReasonCode string `json:"reason_code"`
	Reason     string `json:"reason"`
}
type Component struct {
	Value   string   `json:"value"`
	Members []string `json:"members"`
}
type AppliedRule struct {
	Code string `json:"code"`
	Rule
}
type Unit struct {
	Unit         string            `json:"unit"`
	Product      *string           `json:"product"`
	Time         *string           `json:"time"`
	InSample     *bool             `json:"in_sample"`
	Status       string            `json:"status"`
	Stop         *Stop             `json:"stop"`
	Value        *string           `json:"value"`
	Computable   *bool             `json:"computable"`
	Numerator    *Component        `json:"numerator"`
	Denominator  *Component        `json:"denominator"`
	Excluded     []Exclusion       `json:"excluded"`
	Weights      map[string]string `json:"weights"`
	Rule         *AppliedRule      `json:"rule"`
	RuleVersion  *string           `json:"rule_version"`
	LabelVersion *string           `json:"label_version"`
	Counts       *Counts           `json:"counts"`
	Groups       []Group           `json:"groups"`
	Members      []Member          `json:"members"`
	Conflicts    []Conflict        `json:"conflicts"`
	MissingTotal int               `json:"missing_total"`
	MissingKeys  []string          `json:"missing_keys"`
}
type UnitSummary struct {
	Unit     string  `json:"unit"`
	Product  *string `json:"product"`
	Time     *string `json:"time"`
	InSample *bool   `json:"in_sample"`
	Members  *int    `json:"members"`
	Kept     *int    `json:"kept"`
	Status   string  `json:"status"`
	Stop     *Stop   `json:"stop,omitempty"`
}
type Coefficient struct {
	Term     string        `json:"term"`
	Label    string        `json:"label"`
	Estimate string        `json:"estimate"`
	SE       string        `json:"se"`
	N        int           `json:"n"`
	Units    []UnitSummary `json:"units"`
}
type Membership struct {
	LabelState     string  `json:"label_state,omitempty"`
	Kept           bool    `json:"kept"`
	ReasonCode     string  `json:"reason_code"`
	Reason         string  `json:"reason"`
	Weight         string  `json:"weight"`
	InNumerator    bool    `json:"in_numerator"`
	Group          string  `json:"group"`
	Representative string  `json:"representative"`
	Rule           string  `json:"rule"`
	RuleVersion    *string `json:"rule_version"`
	LabelVersion   *string `json:"label_version"`
}
type Step struct {
	Level string `json:"level"`
	ID    string `json:"id"`
	Label string `json:"label"`
}
type Record struct {
	Key          string      `json:"key"`
	Text         *string     `json:"text"`
	Account      *string     `json:"account"`
	Source       *string     `json:"source"`
	Unit         *string     `json:"unit"`
	Membership   *Membership `json:"membership"`
	Participates *bool       `json:"participates"`
	PathUp       []Step      `json:"path_up"`
	Stop         *Stop       `json:"stop"`
	Status       string      `json:"-"`
}
type Node struct {
	Level        string  `json:"level"`
	ID           string  `json:"id"`
	Label        string  `json:"label"`
	Status       string  `json:"status"`
	Participates *bool   `json:"participates"`
	Stop         *Stop   `json:"stop"`
	Children     []*Node `json:"children"`
}
type Trace struct {
	Root         *Node    `json:"root"`
	MissingTotal int      `json:"missing_total"`
	MissingKeys  []string `json:"missing_keys"`
}
