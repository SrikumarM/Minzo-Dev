// SPDX-License-Identifier: Apache-2.0

package expr

// StatusProvider answers the status functions succeeded, failed, succeededOrFailed, always
// and canceled. The scheduler implements it; names are the dependency names passed to the
// function, empty for the default form.
type StatusProvider interface {
	Status(function string, names []string) (bool, error)
}

// CounterProvider answers counter(prefix, seed). The server implements it with a counter
// stored per pipeline.
type CounterProvider interface {
	Counter(prefix string, seed float64) (float64, error)
}
