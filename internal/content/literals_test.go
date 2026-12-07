package content

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestLiteralCredentials(t *testing.T) {
	for s, want := range map[string][]string{
		`{"command":"x","env":{"GITHUB_TOKEN":"${GITHUB_TOKEN}","AWS_REGION":"us-east-1"}}`: nil,
		`{"command":"x","env":{"DB_PASSWORD":"hunter2","DB_PWD":"x","LOG":"debug"}}`:        {"env.DB_PASSWORD", "env.DB_PWD"},
		`{"command":"x","env":{"API_KEY":"","PORT_KEY":"8080","AUTH":"false"}}`:             nil,
		`{"url":"u","headers":{"Authorization":"Bearer abc","Cookie":"s=1","Accept":"a"}}`:  {"headers.Authorization", "headers.Cookie"},
		`{"url":"u","headers":{"Authorization":"Bearer ${T}","X-Token":"pre-${T}-post"}}`:   nil,
		`{"url":"https://user:pw@example.com/mcp"}`:                                         {"url password"},
		`{"url":"https://example.com/mcp?a=1&access_token=abc&key=${K}#token=x"}`:           {"url query parameter access_token"},
		`{"url":"https://example.com/mcp?token"}`:                                           nil,
		`{"url":"https://example.com/mcp?api%5Fkey=abc&token=%24%7BTOKEN%7D"}`:              {"url query parameter api_key"},
		`{"command":"x","env":{"GIT_AUTHOR_NAME":"bot","KEYBOARD":"us","AUTHORITY":"a"}}`:   nil,
		`{"command":"x","env":{"SECRET":1},"headers":{"Token":null}}`:                       nil,
		`[1]`: nil,
	} {
		if got := LiteralCredentials(json.RawMessage(s)); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", s, got, want)
		}
	}
}

func TestSecretName(t *testing.T) {
	for _, n := range []string{"Authorization", "proxy-authorization", "Cookie", "X-Api-Key", "GITHUB_TOKEN", "CLIENT_SECRET", "DB_PASSWORD", "PGPASSWORD", "MYSQL_PWD", "AWS_CREDENTIALS", "BASIC_AUTH", "X-Auth-Mode", "APIKEY", "Ocp-Apim-Subscription-Key"} {
		if !SecretName(n) {
			t.Errorf("%s: want a secret name", n)
		}
	}
	for _, n := range []string{"Accept", "AWS_REGION", "LOG_LEVEL", "PORT", "url", "GIT_AUTHOR_NAME", "KEYBOARD_LAYOUT", "AUTHORITY", "MONKEY"} {
		if SecretName(n) {
			t.Errorf("%s: want not a secret name", n)
		}
	}
}
