// Package jsonc reads and edits JSON objects containing comments and trailing commas.
package jsonc

import (
	"bytes"
	"fmt"
)

// scan masks comments with spaces, keeping offsets and line breaks intact.
func scan(data []byte) (plain []byte, comments [][2]int, err error) {
	plain = bytes.Clone(data)
	for i := 0; i < len(data); {
		switch {
		case data[i] == '"':
			i++
			for i < len(data) {
				c := data[i]
				i++
				if c == '"' {
					break
				}
				if c == '\\' && i < len(data) {
					i++
				}
			}
		case bytes.HasPrefix(data[i:], []byte("//")):
			start := i
			for i < len(data) && data[i] != '\n' && data[i] != '\r' {
				i++
			}
			comments = append(comments, [2]int{start, i})
		case bytes.HasPrefix(data[i:], []byte("/*")):
			start := i
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return nil, nil, fmt.Errorf("unterminated block comment at byte %d", i+1)
			}
			i += end + 4
			comments = append(comments, [2]int{start, i})
		default:
			i++
		}
	}
	for _, span := range comments {
		for i := span[0]; i < span[1]; i++ {
			if data[i] != '\n' && data[i] != '\r' {
				plain[i] = ' '
			}
		}
	}
	return plain, comments, nil
}

func space(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

// Normalize masks comments and trailing commas. The caller still validates the JSON.
func Normalize(data []byte) ([]byte, error) {
	plain, _, err := scan(data)
	if err != nil {
		return nil, err
	}
	stripTrailing(plain)
	return plain, nil
}

// stripTrailing only removes commas after a potential value, so malformed
// containers such as [,] and [1,,] still fail JSON validation.
func stripTrailing(plain []byte) {
	prev, before := -1, -1
	inString := false
	for i := 0; i < len(plain); i++ {
		b := plain[i]
		if inString {
			switch b {
			case '\\':
				i++
			case '"':
				inString = false
				before, prev = prev, i
			}
			continue
		}
		if space(b) {
			continue
		}
		if b == '"' {
			inString = true
			continue
		}
		if (b == '}' || b == ']') && prev >= 0 && plain[prev] == ',' && before >= 0 &&
			!bytes.ContainsRune([]byte("{[,:"), rune(plain[before])) {
			plain[prev] = ' '
		}
		before, prev = prev, i
	}
}
