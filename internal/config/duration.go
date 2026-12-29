package config

import (
	"fmt"
	"time"
)

// DurationEnv reads a bounded Go duration from an optional operator setting.
func DurationEnv(lookup func(string) (string, bool), name string, fallback, lower, upper time.Duration) (time.Duration, error) {
	raw, set := lookup(name)
	if !set {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value < lower || value > upper || value%time.Millisecond != 0 {
		return 0, fmt.Errorf("%s must be a whole-millisecond duration between %s and %s", name, lower, upper)
	}
	return value, nil
}
