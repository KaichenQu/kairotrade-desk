package terminal

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This streaming formatter consumes only short Markdown prefixes. It never waits
// for a paragraph or rewrites scrollback, and leaves links as copyable text.
type markdownStream struct {
	w                                     *workspace
	prefix, partial                       string
	started, fence, fenceLine, bold, code bool
	marker                                rune
	style                                 string
}

func (m *markdownStream) write(text string) {
	text = m.partial + text
	m.partial = ""
	for len(text) > 0 {
		if !utf8.FullRuneInString(text) {
			m.partial = text
			return
		}
		r, size := utf8.DecodeRuneInString(text)
		text = text[size:]
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			continue
		}
		if r == '\n' {
			m.flushPrefix()
			m.flushMarker()
			if m.started {
				fmt.Fprint(m.w.out, "\x1b[0m")
			}
			fmt.Fprintln(m.w.out)
			m.started, m.fenceLine, m.bold, m.code = false, false, false, false
			m.style = ""
			continue
		}
		if !m.started {
			m.prefix += string(r)
			if m.fence {
				if strings.HasPrefix("```", m.prefix) && len(m.prefix) < 3 {
					continue
				}
				if m.prefix == "```" {
					m.fence = false
					m.fenceLine = true
					m.start("90", "  └─ ")
					m.prefix = ""
					continue
				}
				m.start("36", "    ")
				m.flushPrefix()
				continue
			}
			switch {
			case m.prefix == "```":
				m.fence, m.fenceLine = true, true
				m.start("90", "  ┌─ ")
				m.prefix = ""
			case strings.HasPrefix("```", m.prefix):
				continue
			case strings.Trim(m.prefix, "#") == "" && len(m.prefix) <= 6:
				continue
			case strings.HasSuffix(m.prefix, " ") && len(m.prefix) > 1 && len(m.prefix) <= 7 && strings.Trim(strings.TrimSuffix(m.prefix, " "), "#") == "":
				m.start("1;"+accent, "  ")
				m.prefix = ""
			case m.prefix == "-" || m.prefix == ">":
				continue
			case m.prefix == "- ":
				m.start("", "  "+m.w.paint(accent, "• "))
				m.prefix = ""
			case m.prefix == "> ":
				m.start("90", "  │ ")
				m.prefix = ""
			default:
				m.start("", "  ")
				m.flushPrefix()
			}
			continue
		}
		if m.fence || m.fenceLine {
			fmt.Fprint(m.w.out, string(r))
		} else {
			m.inline(r)
		}
	}
}

func (m *markdownStream) start(style, indent string) {
	m.started = true
	m.style = style
	fmt.Fprint(m.w.out, indent)
	m.restore()
}

func (m *markdownStream) restore() {
	style := m.style
	if m.bold {
		style = "1"
	}
	if m.code {
		style = "36"
	}
	if style == "" {
		style = "0"
	}
	fmt.Fprint(m.w.out, "\x1b["+style+"m")
}

func (m *markdownStream) inline(r rune) {
	if m.marker == '*' {
		m.marker = 0
		if r == '*' {
			m.bold = !m.bold
			m.restore()
			return
		}
		fmt.Fprint(m.w.out, "*")
	}
	if r == '`' {
		m.code = !m.code
		m.restore()
		return
	}
	if r == '*' && !m.code {
		m.marker = r
		return
	}
	fmt.Fprint(m.w.out, string(r))
}

func (m *markdownStream) flushMarker() {
	if m.marker != 0 {
		fmt.Fprint(m.w.out, string(m.marker))
		m.marker = 0
	}
}

func (m *markdownStream) flushPrefix() {
	if m.prefix == "" {
		return
	}
	if !m.started {
		m.start("", "  ")
	}
	text := m.prefix
	m.prefix = ""
	for _, r := range text {
		if m.fence || m.fenceLine {
			fmt.Fprint(m.w.out, string(r))
		} else {
			m.inline(r)
		}
	}
}

func (m *markdownStream) close() {
	if m.partial != "" {
		m.partial = ""
		m.inline(utf8.RuneError)
	}
	m.flushPrefix()
	m.flushMarker()
	if m.started {
		fmt.Fprint(m.w.out, "\x1b[0m")
	}
}
