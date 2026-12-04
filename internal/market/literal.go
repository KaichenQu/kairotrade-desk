package market

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// literalParser accepts data, never expressions, calls, methods or executable JS.
type literalParser struct {
	s        string
	i, nodes int
}

func (p *literalParser) space() {
	for p.i < len(p.s) {
		if strings.ContainsRune(" \n\r\t", rune(p.s[p.i])) {
			p.i++
			continue
		}
		if strings.HasPrefix(p.s[p.i:], "//") {
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
			continue
		}
		if strings.HasPrefix(p.s[p.i:], "/*") {
			j := strings.Index(p.s[p.i+2:], "*/")
			if j < 0 {
				return
			}
			p.i += j + 4
			continue
		}
		break
	}
}

func (p *literalParser) quoted() (string, error) {
	quote := p.s[p.i]
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		p.i++
		if c == quote {
			return b.String(), nil
		}
		if c < ' ' {
			return "", errors.New("SOURCE_SCHEMA_CHANGED")
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if p.i >= len(p.s) {
			break
		}
		c = p.s[p.i]
		p.i++
		switch c {
		case '\'', '"', '\\', '/':
			b.WriteByte(c)
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'u', 'x':
			count := 4
			if c == 'x' {
				count = 2
			}
			if p.i+count > len(p.s) {
				return "", errors.New("SOURCE_SCHEMA_CHANGED")
			}
			n, e := strconv.ParseUint(p.s[p.i:p.i+count], 16, 32)
			if e != nil {
				return "", errors.New("SOURCE_SCHEMA_CHANGED")
			}
			p.i += count
			if n >= 0xD800 && n <= 0xDBFF && p.i+6 <= len(p.s) && p.s[p.i:p.i+2] == "\\u" {
				low, e := strconv.ParseUint(p.s[p.i+2:p.i+6], 16, 32)
				if e == nil && low >= 0xDC00 && low <= 0xDFFF {
					n = 0x10000 + (n-0xD800)*0x400 + low - 0xDC00
					p.i += 6
				}
			}
			b.WriteRune(rune(n))
		default:
			return "", errors.New("SOURCE_SCHEMA_CHANGED")
		}
	}
	return "", errors.New("SOURCE_SCHEMA_CHANGED")
}

func ident(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

var literalNumber = regexp.MustCompile(`^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?`)

func (p *literalParser) value(depth int) (any, error) {
	p.space()
	p.nodes++
	bad := errors.New("SOURCE_SCHEMA_CHANGED")
	if depth > 12 || p.nodes > 300000 || p.i >= len(p.s) {
		return nil, bad
	}
	c := p.s[p.i]
	if c == '\'' || c == '"' {
		return p.quoted()
	}
	if c == '[' {
		p.i++
		a := []any{}
		p.space()
		for p.i < len(p.s) && p.s[p.i] != ']' {
			v, e := p.value(depth + 1)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
			p.space()
			if p.i >= len(p.s) {
				return nil, bad
			}
			if p.s[p.i] == ']' {
				break
			}
			if p.s[p.i] != ',' {
				return nil, bad
			}
			p.i++
			p.space()
		}
		if p.i >= len(p.s) || p.s[p.i] != ']' {
			return nil, bad
		}
		p.i++
		return a, nil
	}
	if c == '{' {
		p.i++
		m := M{}
		p.space()
		for p.i < len(p.s) && p.s[p.i] != '}' {
			key := ""
			if p.s[p.i] == '\'' || p.s[p.i] == '"' {
				v, e := p.quoted()
				if e != nil {
					return nil, e
				}
				key = v
			} else {
				start := p.i
				for p.i < len(p.s) && ident(p.s[p.i]) {
					p.i++
				}
				if start == p.i {
					return nil, bad
				}
				key = p.s[start:p.i]
			}
			if key == "__proto__" || key == "prototype" || key == "constructor" {
				return nil, bad
			}
			p.space()
			if p.i >= len(p.s) || p.s[p.i] != ':' {
				return nil, bad
			}
			p.i++
			v, e := p.value(depth + 1)
			if e != nil {
				return nil, e
			}
			m[key] = v
			p.space()
			if p.i >= len(p.s) {
				return nil, bad
			}
			if p.s[p.i] == '}' {
				break
			}
			if p.s[p.i] != ',' {
				return nil, bad
			}
			p.i++
			p.space()
		}
		if p.i >= len(p.s) || p.s[p.i] != '}' {
			return nil, bad
		}
		p.i++
		return m, nil
	}
	for _, word := range []string{"true", "false", "null"} {
		if strings.HasPrefix(p.s[p.i:], word) && (p.i+len(word) == len(p.s) || !ident(p.s[p.i+len(word)])) {
			p.i += len(word)
			if word == "null" {
				return nil, nil
			}
			return word == "true", nil
		}
	}
	match := literalNumber.FindString(p.s[p.i:])
	if match != "" {
		p.i += len(match)
		f, e := strconv.ParseFloat(match, 64)
		if e != nil || math.IsInf(f, 0) {
			return nil, bad
		}
		return f, nil
	}
	return nil, bad
}
