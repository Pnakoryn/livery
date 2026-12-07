package content

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestParsePrerequisite(t *testing.T) {
	commit := strings.Repeat("a", 40)
	for _, ok := range []string{
		`{"path": "~/.kiro/skills/vendor", "upstream": "https://example.com/v.git"}`,
		`{"path": "tools/gen", "upstream": "u", "commit": "` + commit + `"}`,
		`{"path": "~/x", "upstream": "u", "commit": "` + strings.Repeat("b", 64) + `"}`,
	} {
		if _, err := ParsePrerequisite([]byte(ok)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for bad, want := range map[string]string{
		`{"path": "/etc/x", "upstream": "u"}`:                                           "must be ~/<path>",
		`{"path": "~/../x", "upstream": "u"}`:                                           "must be ~/<path>",
		`{"path": "../x", "upstream": "u"}`:                                             "must be ~/<path>",
		`{"path": "~other/x", "upstream": "u"}`:                                         "must be ~/<path>",
		`{"path": "a//b", "upstream": "u"}`:                                             "must be ~/<path>",
		`{"path": ".", "upstream": "u"}`:                                                "must be ~/<path>",
		`{"path": "~/.", "upstream": "u"}`:                                              "must be ~/<path>",
		`{"path": "~/", "upstream": "u"}`:                                               "must be ~/<path>",
		`{"path": "~/x"}`:                                                               "upstream must say",
		`{"path": "~/x", "upstream": "u", "commit": "abc"}`:                             "full commit ID",
		`{"path": "~/x", "upstream": "u", "commit": "` + strings.ToUpper(commit) + `"}`: "full commit ID",
		`{"path": "~/x", "upstream": "u", "pin": "x"}`:                                  "unknown field",
		`{"path": "~/x", "upstream": "u"} {}`:                                           "more than one JSON value",
		`[]`:                                                                            "must be a JSON object",
	} {
		_, err := ParsePrerequisite([]byte(bad))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want it to say %q", bad, err, want)
		}
	}
}

func TestLoadPrerequisites(t *testing.T) {
	items, err := LoadLayer(fstest.MapFS{
		"prerequisites/vendor.json": {Data: []byte(`{"path": "~/v", "upstream": "u"}`)},
	}, "base")
	if err != nil || len(items) != 1 || items[0].Kind != PrerequisiteKind || items[0].Name != "vendor" ||
		items[0].Prerequisite.Path != "~/v" || items[0].Origin != "prerequisites/vendor.json" {
		t.Fatalf("items %+v, err %v", items, err)
	}
	for name, fs := range map[string]fstest.MapFS{
		"not json file": {"prerequisites/vendor.txt": {Data: []byte("x")}},
		"folder":        {"prerequisites/vendor/a.json": {Data: []byte("{}")}},
		"bad name":      {"prerequisites/Vendor_X.json": {Data: []byte(`{"path": "~/v", "upstream": "u"}`)}},
		"bad content":   {"prerequisites/vendor.json": {Data: []byte(`{"path": "/v", "upstream": "u"}`)}},
	} {
		if _, err := LoadLayer(fs, "base"); err == nil || !strings.Contains(err.Error(), "prerequisites/") {
			t.Errorf("%s: error %v, want one naming the file", name, err)
		}
	}
}

func TestCombineKeepsASharedPrerequisiteOnce(t *testing.T) {
	pre := func(layer, commit string) Item {
		return Item{Kind: PrerequisiteKind, Name: "v", Layer: layer, Origin: "prerequisites/v.json",
			Prerequisite: Prerequisite{Path: "~/v", Upstream: "u", Commit: commit}}
	}
	items, _, err := Combine(nil, [][]Item{{pre("team:a", "")}, {pre("team:b", "")}}, nil, true)
	if err != nil || len(items) != 1 {
		t.Fatalf("same prerequisite in two teams: items %v, err %v", items, err)
	}
	if _, _, err := Combine(nil, [][]Item{{pre("team:a", "")}, {pre("team:b", strings.Repeat("c", 40))}}, nil, true); err == nil {
		t.Error("different prerequisites of one name in two teams: want a clash")
	}
}
