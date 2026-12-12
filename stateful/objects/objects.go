// Package objects holds the single-owner objects of the experiments: Counter
// (tests 1 and 3) and Event (test 2). Each implements owner.Object. Their
// methods only ever run on the object's owner goroutine, so none of them use
// locks.
package objects

import "final-project-stateful-serverless/stateful/owner"

// Factories returns the object kinds the owner node hosts.
func Factories() map[string]owner.Factory {
	return map[string]owner.Factory{
		"counter": func(string) owner.Object { return NewCounter() },
		"event":   func(string) owner.Object { return NewEvent() },
	}
}
