package design

import "slices"

// Steps of an experiment. Any other name in an order is a trait that is
// measured there.
var steps = []string{"assign", "present", "check", "mediator", "outcome", "follow"}

func checkOrder(order []string) error {
	if len(order) == 0 {
		return nil
	}
	at := func(step string) int { return slices.Index(order, step) }
	if !distinct(order) || at("assign") < 0 || at("present") < at("assign") || at("outcome") < at("present") {
		return invalid("order")
	}
	return nil
}

// Timing says what the order of the steps does to the measures.
func Timing(order []string) []Note {
	out := []Note{}
	present := slices.Index(order, "present")
	for i, step := range order {
		if present >= 0 && i > present && (step == "mediator" || !slices.Contains(steps, step)) {
			out = append(out, note("recall", step))
		}
	}
	if i := slices.Index(order, "check"); i >= 0 && i < slices.Index(order, "outcome") {
		out = append(out, note("prompt", "check"))
	}
	return out
}
