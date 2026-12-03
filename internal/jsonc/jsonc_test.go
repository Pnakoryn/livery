package jsonc

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestNormalize(t *testing.T) {
	for _, raw := range []string{
		`{ "url": "https://example.test/ /* literal */", "quote": "a\\\"//b", /* c */ }`,
		"{\"a\":[1, // line comment\r\n],}\n// end",
	} {
		got, err := Normalize([]byte(raw))
		if err != nil || len(got) != len(raw) || !json.Valid(got) {
			t.Errorf("Normalize(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{
		`{"a": /* incomplete`, `{"a":1,,}`, `{,}`, `{"a":[,]}`, `{"a":,}`,
		`{"a":1 /* comment */ "b":2}`, `{"a":fal/* comment */se}`, `{} {}`,
	} {
		if got, err := Normalize([]byte(raw)); err == nil && json.Valid(got) {
			t.Errorf("accepted malformed JSONC %q as %q", raw, got)
		}
	}
}

func TestRewrite(t *testing.T) {
	for _, tc := range []struct {
		name, input, want, output string
	}{
		{"insert into empty", "{\n  // keep\n}\n", `{"new":1}`, "{\n  // keep\n  \"new\":1\n}\n"},
		{"append after inline comment", "{\n  \"a\": 1 // keep\n}\n", `{"a":1,"b":2}`, "{\n  \"a\": 1, // keep\n  \"b\":2\n}\n"},
		{"remove last list entry", `{"a":[1, /* before */ 2 /* after */]}`, `{"a":[1]}`, `{"a":[1 /* before */  /* after */]}`},
		{"remove all with trailing comma", `{"a":[/* keep */ 1,2,]}`, `{"a":[]}`, `{"a":[/* keep */ ]}`},
		{"nested edit with duplicate key", `{"a":0,"a":{/* keep */"number":1e999,"x":1,}}`, `{"a":0,"a":{"number":1e999,"x":2}}`, `{"a":0,"a":{/* keep */"number":1e999,"x":2,}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Rewrite([]byte(tc.input), []byte(tc.want))
			if err != nil || string(got) != tc.output {
				t.Fatalf("got %q (%v), want %q", got, err, tc.output)
			}
			plain, err := Normalize(got)
			var compact bytes.Buffer
			if err != nil || json.Compact(&compact, plain) != nil || compact.String() != tc.want {
				t.Fatalf("rewritten JSONC has the wrong value: %s (%v)", plain, err)
			}
		})
	}
}

func TestRewriteBlankDocument(t *testing.T) {
	want := []byte(`{"new":1}`)
	blank := []byte(" \t\r\n")
	if got, err := Rewrite(blank, want); err != nil || !json.Valid(got) || !bytes.HasPrefix(got, blank) {
		t.Fatalf("Rewrite on JSON whitespace = %q, %v", got, err)
	}
	for _, invalid := range []string{"\f", "\v", "\u00a0"} {
		if got, err := Rewrite([]byte(invalid), want); err == nil {
			t.Errorf("Rewrite(%q) accepted invalid whitespace: %q", invalid, got)
		}
	}
}
