package core

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// node is a JSON value that remembers where in the body it was written.
type node struct {
	at, end int
	kind    byte // '{' '[' 's'tring 'n'umber 'b'ool 'z' (null)
	text    string
	keys    []string
	keyAt   []int
	kids    []*node
}

func (n *node) get(key string) *node {
	for i, k := range n.keys {
		if k == key {
			return n.kids[i]
		}
	}
	return nil
}

// str is the value of a string node, "" for anything else.
func (n *node) str() string {
	if n == nil || n.kind != 's' {
		return ""
	}
	return n.text
}

// value converts to what encoding/json writes; numbers keep their spelling.
func (n *node) value() any {
	switch n.kind {
	case '{':
		m := make(map[string]any, len(n.keys))
		for i, k := range n.keys {
			m[k] = n.kids[i].value()
		}
		return m
	case '[':
		a := make([]any, len(n.kids))
		for i, c := range n.kids {
			a[i] = c.value()
		}
		return a
	case 's':
		return n.text
	case 'n':
		return json.Number(n.text)
	case 'b':
		return n.text == "true"
	}
	return nil
}

const maxDepth = 1000

type parser struct {
	b     []byte
	i     int
	depth int
}

type syntaxError struct{ at int }

func (p *parser) fail() { panic(syntaxError{p.i}) }

func (p *parser) peek() byte {
	if p.i < len(p.b) {
		return p.b[p.i]
	}
	return 0
}

func (p *parser) space() {
	for p.i < len(p.b) && strings.IndexByte(" \t\r\n", p.b[p.i]) >= 0 {
		p.i++
	}
}

func (p *parser) expect(c byte) {
	if p.i >= len(p.b) || p.b[p.i] != c {
		p.fail()
	}
	p.i++
}

// parse reads exactly one JSON value. On failure it returns the offset of the first byte that keeps
// the body from being one.
func parse(b []byte) (root *node, bad int) {
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			return nil, i
		}
		i += size
	}
	defer func() {
		if e := recover(); e != nil {
			s, ok := e.(syntaxError)
			if !ok {
				panic(e)
			}
			root, bad = nil, s.at
		}
	}()
	p := &parser{b: b}
	root = p.node()
	p.space()
	if p.i < len(b) {
		p.fail()
	}
	return root, 0
}

func (p *parser) node() *node {
	p.space()
	n := &node{at: p.i}
	switch c := p.peek(); {
	case c == '{', c == '[':
		if p.depth++; p.depth > maxDepth {
			p.fail()
		}
		n.kind = c
		closing := byte(']')
		if c == '{' {
			closing = '}'
		}
		p.i++
		p.space()
		for p.peek() != closing {
			if c == '{' {
				p.space()
				n.keyAt = append(n.keyAt, p.i)
				n.keys = append(n.keys, p.string())
				p.space()
				p.expect(':')
			}
			n.kids = append(n.kids, p.node())
			p.space()
			if p.peek() != ',' {
				break
			}
			p.i++
			p.space()
			if p.peek() == closing {
				p.fail()
			}
		}
		p.expect(closing)
		p.depth--
	case c == '"':
		n.kind, n.text = 's', p.string()
	case c == 't':
		n.kind, n.text = 'b', p.word("true")
	case c == 'f':
		n.kind, n.text = 'b', p.word("false")
	case c == 'n':
		n.kind = 'z'
		p.word("null")
	case c == '-' || c >= '0' && c <= '9':
		n.kind, n.text = 'n', p.number()
	default:
		p.fail()
	}
	n.end = p.i
	return n
}

func (p *parser) word(w string) string {
	for i := range len(w) {
		p.expect(w[i])
	}
	return w
}

func (p *parser) digits() {
	if c := p.peek(); c < '0' || c > '9' {
		p.fail()
	}
	for c := p.peek(); c >= '0' && c <= '9'; c = p.peek() {
		p.i++
	}
}

func (p *parser) number() string {
	start := p.i
	if p.peek() == '-' {
		p.i++
	}
	if p.peek() == '0' {
		p.i++
	} else {
		p.digits()
	}
	if p.peek() == '.' {
		p.i++
		p.digits()
	}
	if c := p.peek(); c == 'e' || c == 'E' {
		p.i++
		if c := p.peek(); c == '+' || c == '-' {
			p.i++
		}
		p.digits()
	}
	return string(p.b[start:p.i])
}

func (p *parser) string() string {
	p.expect('"')
	var out strings.Builder
	for {
		if p.i >= len(p.b) || p.b[p.i] < 0x20 {
			p.fail()
		}
		c := p.b[p.i]
		if c == '"' {
			p.i++
			return out.String()
		}
		if c != '\\' {
			out.WriteByte(c)
			p.i++
			continue
		}
		at := p.i
		p.i++
		switch e := p.peek(); e {
		case '"', '\\', '/':
			out.WriteByte(e)
			p.i++
		case 'b', 'f', 'n', 'r', 't':
			out.WriteByte("\b\f\n\r\t"[strings.IndexByte("bfnrt", e)])
			p.i++
		case 'u':
			r := p.hex()
			// Half a surrogate pair is not a character; replacing it would change what was sent.
			if r >= 0xD800 && r <= 0xDFFF {
				var low rune
				if r < 0xDC00 && p.peek() == '\\' && p.i+1 < len(p.b) && p.b[p.i+1] == 'u' {
					p.i++
					low = p.hex()
				}
				if low < 0xDC00 || low > 0xDFFF {
					panic(syntaxError{at})
				}
				r = 0x10000 + (r-0xD800)<<10 + (low - 0xDC00)
			}
			out.WriteRune(r)
		default:
			p.fail()
		}
	}
}

// hex reads the four digits after "\u"; p.i is at the 'u'.
func (p *parser) hex() rune {
	p.expect('u')
	if p.i+4 > len(p.b) {
		p.i = len(p.b)
		p.fail()
	}
	v, err := strconv.ParseUint(string(p.b[p.i:p.i+4]), 16, 32)
	if err != nil {
		p.fail()
	}
	p.i += 4
	return rune(v)
}
