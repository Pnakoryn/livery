package content

import (
	"encoding/json"
	"slices"
	"testing"
)

// literalKeys are the keys LiteralCredentials returns for server.
func literalKeys(server string) []string {
	var keys []string
	for _, l := range LiteralCredentials(json.RawMessage(server)) {
		keys = append(keys, l.Key)
	}
	return keys
}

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
		// #67: a number is a PIN where the key names a password or secret, a setting elsewhere.
		`{"command":"x","env":{"ADMIN_PWD":"12345678","DB_PASSWORD":"0000","CLIENT_SECRET":"42","TOKEN_TTL":"3600","API_KEY_ID":"7"}}`: {"env.ADMIN_PWD", "env.CLIENT_SECRET", "env.DB_PASSWORD"},
		`{"url":"https://user:1234@example.com/mcp"}`: {"url password"},
		// #67: the url password follows the rule of the other fields.
		`{"url":"https://user:@example.com/mcp"}`:         nil,
		`{"url":"https://u:pre-${PASS}@example.com/mcp"}`: nil,
		`{"url":"https://u:${PASS}@example.com/mcp"}`:     nil,
		`{"url":"https://user@example.com/mcp"}`:          nil,
	} {
		if got := literalKeys(s); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", s, got, want)
		}
	}
}

// The value comes back for comparing, as written in the server.
func TestLiteralCredentialsValues(t *testing.T) {
	got := LiteralCredentials(json.RawMessage(`{"url":"https://u:pw@h/?api_key=k%31","headers":{"Authorization":"Bearer t0k"}}`))
	want := []Literal{{"headers.Authorization", "Bearer t0k"}, {"url password", "pw"}, {"url query parameter api_key", "k1"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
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
