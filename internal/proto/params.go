package proto

import (
	"encoding/json"
	"math"
	"strconv"
)

// ParamText is a run parameter as text, where only text fits (a step's
// PIPER_PARAM_<name>, an MLflow param): a string is itself, anything else is
// JSON, with an object's keys sorted.
func ParamText(value any) string {
	switch v := WholeNumbers(value).(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	default:
		data, _ := json.Marshal(v) // parameters come from JSON, so they fit in it
		return string(data)
	}
}

// WholeNumbers returns a parameter value with its whole numbers as integers.
// Parameters are read from JSON, which makes every number a float64, and Go
// prints one million of those as 1e+06.
func WholeNumbers(value any) any {
	switch v := value.(type) {
	case float64:
		// Up to 2^53 a float64 holds every integer exactly.
		if v == math.Trunc(v) && math.Abs(v) <= 1<<53 {
			return int64(v)
		}
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = WholeNumbers(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = WholeNumbers(item)
		}
		return out
	}
	return value
}
