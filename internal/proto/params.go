package proto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Params are the parameters of a run or a step by name. JSON of them is read
// into this type and not into a plain map, which makes every number a float64:
// that changes an integer over 2^53, such as a seed made of a time.
type Params map[string]any

func (p *Params) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var read map[string]any
	if err := decoder.Decode(&read); err != nil {
		return err
	}
	for name, value := range read {
		exact, err := withNumbers(value)
		if err != nil {
			return fmt.Errorf("params.%s: %w", name, err)
		}
		read[name] = exact
	}
	*p = read
	return nil
}

// withNumbers makes an integer of each whole number in value and a float64 of
// each other one.
func withNumbers(value any) (any, error) {
	var err error
	switch v := value.(type) {
	case json.Number:
		return number(v.String())
	case []any:
		for i := range v {
			if v[i], err = withNumbers(v[i]); err != nil {
				return nil, err
			}
		}
	case map[string]any:
		for key := range v {
			if v[key], err = withNumbers(v[key]); err != nil {
				return nil, err
			}
		}
	}
	return value, nil
}

func number(text string) (any, error) {
	if !strings.ContainsAny(text, ".eE") {
		if v, err := strconv.ParseInt(text, 10, 64); err == nil {
			return v, nil
		}
		if v, err := strconv.ParseUint(text, 10, 64); err == nil {
			return v, nil
		}
		// JSON writes the float64 1e20 with all its zeros, and that one is kept.
		if v, err := strconv.ParseFloat(text, 64); err == nil && strconv.FormatFloat(v, 'f', -1, 64) == text {
			return v, nil
		}
		return nil, fmt.Errorf("%s has more than 64 bits; give it as text", text)
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil, fmt.Errorf("%s is too large", text)
	}
	// 1e6 and 3.0 are whole too. Up to 2^53 a float64 holds every integer exactly.
	if v == math.Trunc(v) && math.Abs(v) <= 1<<53 {
		return int64(v), nil
	}
	return v, nil
}

// ParamText is a run parameter as text, where only text fits (a step's
// PIPER_PARAM_<name>, an MLflow param): a string is itself, anything else is
// JSON, with an object's keys sorted.
func ParamText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	default:
		data, _ := json.Marshal(v) // parameters come from JSON, so they fit in it
		return string(data)
	}
}
