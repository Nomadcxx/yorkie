// Package grab carries the steps of one download from the code doing the work
// to whoever shows them. The reporter travels in the context, so sources and
// finders need no extra parameters.
package grab

import "context"

type State int

const (
	Running State = iota
	Done
	// Missed is an index that answered without a usable match.
	Missed
	Failed
)

// Step is one line of a grab. A later step with the same Key replaces it.
// Text holds fixed wording and service names only, never a code, a password
// or anything a service returned.
type Step struct {
	Key   string
	Text  string
	State State
}

type reporterKey struct{}

// With returns a context whose steps go to report.
func With(ctx context.Context, report func(Step)) context.Context {
	return context.WithValue(ctx, reporterKey{}, report)
}

// Report sends a step to the context's reporter, if it has one.
func Report(ctx context.Context, key, text string, state State) {
	if report, ok := ctx.Value(reporterKey{}).(func(Step)); ok {
		report(Step{Key: key, Text: text, State: state})
	}
}

// Merge adds a step to a list, replacing an earlier one with the same key.
func Merge(steps []Step, s Step) []Step {
	out := make([]Step, 0, len(steps)+1)
	replaced := false
	for _, old := range steps {
		if old.Key == s.Key {
			old, replaced = s, true
		}
		out = append(out, old)
	}
	if !replaced {
		out = append(out, s)
	}
	return out
}
