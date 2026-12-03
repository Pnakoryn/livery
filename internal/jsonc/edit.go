package jsonc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

type node struct {
	key               string
	start, value, end int
	kind              byte
	children          []node
}

func parseNode(plain []byte) (node, error) {
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.UseNumber()
	return readNode(dec, plain)
}

// readNode uses the validated JSON to locate values in the original document.
func readNode(dec *json.Decoder, plain []byte) (node, error) {
	start := nextToken(plain, int(dec.InputOffset()))
	tok, err := dec.Token()
	if err != nil {
		return node{}, err
	}
	n := node{start: start, value: start, kind: plain[start]}
	if tok == json.Delim('{') || tok == json.Delim('[') {
		for dec.More() {
			childStart := nextToken(plain, int(dec.InputOffset()))
			var key string
			if n.kind == '{' {
				k, err := dec.Token()
				if err != nil {
					return node{}, err
				}
				key = k.(string)
			}
			child, err := readNode(dec, plain)
			if err != nil {
				return node{}, err
			}
			child.start, child.key = childStart, key
			n.children = append(n.children, child)
		}
		if _, err := dec.Token(); err != nil {
			return node{}, err
		}
	}
	n.end = int(dec.InputOffset())
	return n, nil
}

func nextToken(plain []byte, pos int) int {
	for pos < len(plain) && (space(plain[pos]) || plain[pos] == ',' || plain[pos] == ':') {
		pos++
	}
	return pos
}

type edit struct {
	start, end int
	text       []byte
}

type editor struct {
	data, plain, separators, want []byte
	comments                      [][2]int
	edits                         []edit
}

// Rewrite updates data to have the same JSON values as want. It retains the
// original spelling and trivia of unchanged values, including comments.
func Rewrite(data, want []byte) ([]byte, error) {
	separators, comments, err := scan(data)
	if err != nil {
		return nil, err
	}
	plain := bytes.Clone(separators)
	stripTrailing(plain)
	if len(bytes.Trim(plain, " \t\r\n")) == 0 {
		if len(data) == 0 {
			return bytes.Clone(want), nil
		}
		return append(append(bytes.Clone(data), '\n'), want...), nil
	}
	if !json.Valid(plain) || !json.Valid(want) {
		return nil, fmt.Errorf("invalid JSON value")
	}
	oldNode, err := parseNode(plain)
	if err != nil {
		return nil, err
	}
	newNode, err := parseNode(want)
	if err != nil {
		return nil, err
	}
	e := editor{data: data, plain: plain, separators: separators, want: want, comments: comments}
	e.change(oldNode, newNode)
	slices.SortStableFunc(e.edits, func(a, b edit) int { return a.start - b.start })
	var out bytes.Buffer
	pos := 0
	for _, change := range e.edits {
		out.Write(data[pos:change.start])
		out.Write(change.text)
		pos = change.end
	}
	out.Write(data[pos:])
	return out.Bytes(), nil
}

func (e *editor) replace(start, end int, value []byte) {
	var text bytes.Buffer
	for _, span := range e.comments {
		if span[0] >= start && span[1] <= end {
			text.Write(e.data[span[0]:span[1]])
			text.WriteByte('\n')
		}
	}
	text.Write(value)
	e.edits = append(e.edits, edit{start, end, text.Bytes()})
}

func (e *editor) change(old, desired node) {
	if bytes.Equal(e.plain[old.value:old.end], e.want[desired.value:desired.end]) {
		return
	}
	if old.kind != desired.kind || (old.kind != '{' && old.kind != '[') {
		e.replace(old.value, old.end, e.want[desired.value:desired.end])
		return
	}
	// Match objects by key from the end so duplicate keys retain last-wins
	// semantics. List edits keep a subsequence and append new elements.
	matches := make(map[int]int)
	matched := make([]bool, len(desired.children))
	if old.kind == '{' {
		byKey := make(map[string][]int)
		for j, child := range desired.children {
			byKey[child.key] = append(byKey[child.key], j)
		}
		for i := len(old.children) - 1; i >= 0; i-- {
			key := old.children[i].key
			if js := byKey[key]; len(js) > 0 {
				j := js[len(js)-1]
				matches[i], matched[j] = j, true
				byKey[key] = js[:len(js)-1]
			}
		}
	} else {
		j := 0
		for i, child := range old.children {
			if j < len(desired.children) {
				next := desired.children[j]
				if bytes.Equal(e.plain[child.value:child.end], e.want[next.value:next.end]) {
					matches[i], matched[j] = j, true
					j++
				}
			}
		}
	}

	var added [][]byte
	for j, child := range desired.children {
		if !matched[j] {
			added = append(added, e.want[child.start:child.end])
		}
	}
	remaining := len(matches) + len(added)
	trailing := false
	if len(old.children) > 0 {
		trailing = e.commaAfter(old.children[len(old.children)-1].end) >= 0
	}
	for i, child := range old.children {
		comma := e.commaAfter(child.end)
		if j, ok := matches[i]; ok {
			e.change(child, desired.children[j])
			remaining--
			if remaining > 0 || trailing {
				if comma < 0 {
					e.edits = append(e.edits, edit{child.end, child.end, []byte(",")})
				}
				continue
			}
		} else {
			e.replace(child.start, child.end, nil)
		}
		if comma >= 0 {
			e.replace(comma, comma+1, nil)
		}
	}
	if len(added) > 0 {
		e.appendChildren(old, added, trailing)
	}
}

// commaAfter looks through whitespace and comments, including for a trailing comma.
func (e *editor) commaAfter(pos int) int {
	for pos < len(e.separators) && space(e.separators[pos]) {
		pos++
	}
	if pos < len(e.separators) && e.separators[pos] == ',' {
		return pos
	}
	return -1
}

func (e *editor) appendChildren(parent node, added [][]byte, trailing bool) {
	closePos := parent.end - 1
	lineStart := bytes.LastIndexByte(e.data[:closePos], '\n') + 1
	indent := e.data[lineStart:closePos]
	var text []byte
	if lineStart > parent.value && len(bytes.Trim(indent, " \t")) == 0 {
		childIndent := append(bytes.Clone(indent), ' ', ' ')
		if len(parent.children) > 0 {
			first := parent.children[0].start
			start := bytes.LastIndexByte(e.data[:first], '\n') + 1
			if start > parent.value && len(bytes.Trim(e.data[start:first], " \t")) == 0 {
				childIndent = e.data[start:first]
			}
		}
		closePos = lineStart
		newline := []byte("\n")
		if lineStart >= 2 && e.data[lineStart-2] == '\r' {
			newline = []byte("\r\n")
		}
		for i, value := range added {
			text = append(text, childIndent...)
			text = append(text, value...)
			if i+1 < len(added) || trailing {
				text = append(text, ',')
			}
			text = append(text, newline...)
		}
	} else {
		text = bytes.Join(added, []byte(", "))
		if trailing {
			text = append(text, ',')
		}
	}
	e.edits = append(e.edits, edit{closePos, closePos, text})
}
