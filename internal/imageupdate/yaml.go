package imageupdate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// ErrNoKey is returned when the file has no value at the key.
var ErrNoKey = errors.New("the key was not found")

type segment struct {
	name string
	// selector is "field=value" or a number, for an item of a list.
	selector string
}

func parseKey(key string) ([]segment, error) {
	var out []segment
	for key != "" {
		end := strings.IndexAny(key, ".[")
		if end < 0 {
			return append(out, segment{name: key}), nil
		}
		if end > 0 {
			out = append(out, segment{name: key[:end]})
		}
		if key[end] == '.' {
			key = key[end+1:]
			if end == 0 && len(out) == 0 || key == "" {
				return nil, errors.New("the key has an empty part")
			}
			continue
		}
		closing := strings.IndexByte(key, ']')
		if closing < end+2 {
			return nil, errors.New("the key has a [ without its ]")
		}
		out = append(out, segment{selector: key[end+1 : closing]})
		key = strings.TrimPrefix(key[closing+1:], ".")
	}
	if len(out) == 0 {
		return nil, errors.New("the key is empty")
	}
	return out, nil
}

// CheckKey says whether a key can be used.
func CheckKey(key string) error {
	_, err := parseKey(key)
	return err
}

func find(n *yaml.Node, path []segment) *yaml.Node {
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	if len(path) == 0 {
		if n.Kind == yaml.ScalarNode {
			return n
		}
		return nil
	}
	s := path[0]
	switch {
	case s.selector == "" && n.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == s.name {
				return find(n.Content[i+1], path[1:])
			}
		}
	case s.selector != "" && n.Kind == yaml.SequenceNode:
		field, want, byField := strings.Cut(s.selector, "=")
		if !byField {
			if i, err := strconv.Atoi(s.selector); err == nil && i >= 0 && i < len(n.Content) {
				return find(n.Content[i], path[1:])
			}
			return nil
		}
		for _, item := range n.Content {
			if v := find(item, []segment{{name: field}}); v != nil && v.Value == want {
				return find(item, path[1:])
			}
		}
	}
	return nil
}

func locate(data []byte, key string) (*yaml.Node, error) {
	path, err := parseKey(key)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			return nil, ErrNoKey
		} else if err != nil {
			return nil, fmt.Errorf("the file is not valid YAML: %w", err)
		}
		if n := find(&doc, path); n != nil {
			return n, nil
		}
	}
}

// Value reads the value at a key.
func Value(data []byte, key string) (string, error) {
	n, err := locate(data, key)
	if err != nil {
		return "", err
	}
	return n.Value, nil
}

// SetValue changes the value at a key and nothing else: comments, order and layout stay byte for byte.
func SetValue(data []byte, key, value string) ([]byte, error) {
	n, err := locate(data, key)
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(value, "\"'\\\r\n") {
		return nil, fmt.Errorf("%q cannot be written", value)
	}
	start := offset(data, n.Line, n.Column)
	rest := data[start:]
	var length int
	var replacement string
	switch n.Style {
	case yaml.DoubleQuotedStyle, yaml.SingleQuotedStyle:
		quote := rest[0]
		end := bytes.IndexByte(rest[1:], quote)
		if end < 0 {
			return nil, errors.New("the value at the key spans several lines")
		}
		length, replacement = end+2, string(quote)+value+string(quote)
	case 0:
		if !bytes.HasPrefix(rest, []byte(n.Value)) {
			return nil, errors.New("the value at the key spans several lines")
		}
		length, replacement = len(n.Value), value
		// A version like 1.10 would be read back as a number.
		var probe any
		if err := yaml.Unmarshal([]byte("v: "+value), &probe); err != nil || probe.(map[string]any)["v"] != value {
			replacement = strconv.Quote(value)
		}
	default:
		return nil, errors.New("the value at the key is not a plain or quoted text")
	}
	out := append([]byte{}, data[:start]...)
	out = append(out, replacement...)
	return append(out, data[start+length:]...), nil
}

// offset is the byte where a line and a column, counted in characters from 1, begin.
func offset(data []byte, line, column int) int {
	i := 0
	for ; line > 1; line-- {
		i += bytes.IndexByte(data[i:], '\n') + 1
	}
	for ; column > 1; column-- {
		_, size := utf8.DecodeRune(data[i:])
		i += size
	}
	return i
}
