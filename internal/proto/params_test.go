package proto

import (
	"encoding/json"
	"testing"
)

func TestParamText(t *testing.T) {
	for in, want := range map[string]string{
		`"a b"`: "a b", `"[1]"`: "[1]", `1000000`: "1000000", `0.5`: "0.5", `0.00001`: "1e-05",
		`1e6`: "1000000", `1e20`: "1e+20", `123456789012345670000`: "1.2345678901234567e+20", `3.0`: "3", `1760000000000000123`: "1760000000000000123", `-9007199254740993`: "-9007199254740993",
		`18446744073709551615`: "18446744073709551615", `{"seeds": [9007199254740993]}`: `{"seeds":[9007199254740993]}`,
		`true`: "true", `null`: "null",
		`[16, 8, "a b"]`: `[16,8,"a b"]`, `{"b": 2000000, "a": [0.5]}`: `{"a":[0.5],"b":2000000}`,
	} {
		// As a run's params are stored and read again.
		params := Params{}
		for range 2 {
			if len(params) == 0 {
				if err := json.Unmarshal([]byte(`{"p":`+in+`}`), &params); err != nil {
					t.Fatal(err)
				}
			} else {
				stored, err := json.Marshal(params)
				if err != nil {
					t.Fatal(err)
				}
				params = nil
				if err := json.Unmarshal(stored, &params); err != nil {
					t.Fatal(err)
				}
			}
			if got := ParamText(params["p"]); got != want {
				t.Errorf("ParamText(%s) = %s, want %s", in, got, want)
			}
		}
	}
	for _, in := range []string{`{"p": 18446744073709551617}`, `{"p": [1e999]}`, `{"p": 1`, `[1]`} {
		if err := json.Unmarshal([]byte(in), new(Params)); err == nil {
			t.Errorf("%s was read", in)
		}
	}
}
