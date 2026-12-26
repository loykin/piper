package proto

import (
	"encoding/json"
	"testing"
)

func TestParamText(t *testing.T) {
	for in, want := range map[string]string{
		`"a b"`: "a b", `"[1]"`: "[1]", `1000000`: "1000000", `0.5`: "0.5", `0.00001`: "1e-05",
		`true`: "true", `null`: "null",
		`[16, 8, "a b"]`: `[16,8,"a b"]`, `{"b": 2000000, "a": [0.5]}`: `{"a":[0.5],"b":2000000}`,
	} {
		var value any
		if err := json.Unmarshal([]byte(in), &value); err != nil {
			t.Fatal(err)
		}
		if got := ParamText(value); got != want {
			t.Errorf("ParamText(%s) = %s, want %s", in, got, want)
		}
	}
}
