package content

import (
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// SecretName reports whether an env key, header name or url query parameter, compared without
// case, names a value that is usually a credential: Authorization, Proxy-Authorization and
// Cookie; a name containing token, secret, passw or credential; or a name with the word key,
// apikey, auth or pwd, words being separated by anything but a letter or digit (API_KEY,
// X-Auth-Token, MYSQL_PWD, but not KEYBOARD or GIT_AUTHOR_NAME).
func SecretName(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "authorization", "proxy-authorization", "cookie":
		return true
	}
	for _, w := range []string{"token", "secret", "passw", "credential"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	for _, w := range strings.FieldsFunc(n, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') }) {
		switch w {
		case "key", "apikey", "auth", "pwd":
			return true
		}
	}
	return false
}

var plainLiteralRe = regexp.MustCompile(`^(?:-?[0-9]+|true|false)$`)

// literalCredential reports whether v, the value of a key SecretName matches, is written out
// instead of read from a variable: it holds no ${NAME} reference and is not empty, an integer,
// true or false.
func literalCredential(v string) bool {
	return v != "" && !refInRe.MatchString(v) && !plainLiteralRe.MatchString(v)
}

// LiteralCredentials returns where an MCP server holds a credential written out instead of a
// ${NAME} reference: "env.KEY" and "headers.Name" for a key SecretName matches, "url password"
// for scheme://user:pass@, and "url query parameter NAME" for a query parameter SecretName
// matches. It never returns a value. The server is read leniently: a value that is not a string
// is skipped, and a server that is not a JSON object has none.
func LiteralCredentials(server json.RawMessage) []string {
	var obj struct {
		URL     string         `json:"url"`
		Env     map[string]any `json:"env"`
		Headers map[string]any `json:"headers"`
	}
	if json.Unmarshal(server, &obj) != nil {
		return nil
	}
	var out []string
	for _, m := range []struct {
		key  string
		vals map[string]any
	}{{"env", obj.Env}, {"headers", obj.Headers}} {
		var keys []string
		for k, v := range m.vals {
			if s, ok := v.(string); ok && SecretName(k) && literalCredential(s) {
				keys = append(keys, m.key+"."+k)
			}
		}
		sort.Strings(keys)
		out = append(out, keys...)
	}
	if URLPassword(server) {
		out = append(out, "url password")
	}
	out = append(out, urlQueryCredentials(obj.URL)...)
	return out
}

// urlQueryCredentials returns "url query parameter NAME" for each query parameter of u that
// SecretName matches and whose value is a literal credential, in the order they appear. Names
// and values are percent-decoded first, where they can be.
func urlQueryCredentials(u string) []string {
	_, query, ok := strings.Cut(u, "?")
	if !ok {
		return nil
	}
	query, _, _ = strings.Cut(query, "#")
	unescape := func(s string) string {
		if d, err := url.QueryUnescape(s); err == nil {
			return d
		}
		return s
	}
	var out []string
	for p := range strings.SplitSeq(query, "&") {
		name, val, _ := strings.Cut(p, "=")
		name, val = unescape(name), unescape(val)
		if SecretName(name) && literalCredential(val) {
			out = append(out, "url query parameter "+name)
		}
	}
	return out
}
