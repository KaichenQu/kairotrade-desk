package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"kairotrade/internal/core"
)

type terminalKey struct {
	name string
	text rune
}

// One owner reads stdin. Editing restores canonical input before any
// model request, so Ctrl+C can still cancel the request through os/signal.
type keyboard struct {
	file    *os.File
	history []string
}

func (k *keyboard) raw() (func(), error) {
	restore, err := rawTerminal(k.file.Fd())
	runtime.KeepAlive(k.file)
	if err != nil {
		return nil, core.Copy("无法启用终端方向键，请使用 TERM=dumb 模式", "Could not enable arrow-key input. Use TERM=dumb.")
	}
	return func() { restore(); runtime.KeepAlive(k.file) }, nil
}

func (k *keyboard) byte(ctx context.Context) (byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		value, ok, err := terminalByte(k.file.Fd())
		runtime.KeepAlive(k.file)
		if err != nil {
			return 0, err
		}
		if ok {
			return value, nil
		}
		// VTIME bounds normal reads; this also avoids spinning on nonblocking fds.
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func (k *keyboard) key(ctx context.Context) (terminalKey, error) {
	first, err := k.byte(ctx)
	if err != nil {
		return terminalKey{}, err
	}
	if first == 27 {
		tail, cancel := context.WithTimeout(ctx, 160*time.Millisecond)
		defer cancel()
		next, err := k.byte(tail)
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return terminalKey{name: "escape"}, nil
		}
		if err != nil {
			return terminalKey{}, err
		}
		if next != '[' && next != 'O' {
			return terminalKey{name: "escape"}, nil
		}
		var sequence strings.Builder
		for sequence.Len() < 24 {
			b, err := k.byte(tail)
			if err != nil {
				if ctx.Err() != nil {
					return terminalKey{}, ctx.Err()
				}
				return terminalKey{name: "ignored"}, nil
			}
			sequence.WriteByte(b)
			if b >= 0x40 && b <= 0x7e {
				break
			}
		}
		value := sequence.String()
		if value == "200~" {
			return terminalKey{name: "paste-start"}, nil
		}
		if value == "201~" {
			return terminalKey{name: "paste-end"}, nil
		}
		names := map[byte]string{'A': "up", 'B': "down", 'C': "right", 'D': "left", 'H': "home", 'F': "end"}
		if value != "" {
			if name := names[value[len(value)-1]]; name != "" {
				return terminalKey{name: name}, nil
			}
		}
		switch value {
		case "1~", "7~":
			return terminalKey{name: "home"}, nil
		case "4~", "8~":
			return terminalKey{name: "end"}, nil
		case "3~":
			return terminalKey{name: "delete"}, nil
		}
		return terminalKey{name: "ignored"}, nil
	}
	switch first {
	case '\r', '\n':
		return terminalKey{name: "enter"}, nil
	case 3:
		return terminalKey{name: "cancel"}, nil
	case 4:
		return terminalKey{name: "eof"}, nil
	case 8, 127:
		return terminalKey{name: "backspace"}, nil
	case 1:
		return terminalKey{name: "home"}, nil
	case 5:
		return terminalKey{name: "end"}, nil
	case 11:
		return terminalKey{name: "kill-end"}, nil
	case 21:
		return terminalKey{name: "kill-start"}, nil
	case 23:
		return terminalKey{name: "kill-word"}, nil
	}
	data := []byte{first}
	for !utf8.FullRune(data) && len(data) < utf8.UTFMax {
		next, err := k.byte(ctx)
		if err != nil {
			return terminalKey{}, err
		}
		data = append(data, next)
	}
	r, _ := utf8.DecodeRune(data)
	if r == utf8.RuneError || unicode.IsControl(r) {
		return terminalKey{name: "ignored"}, nil
	}
	return terminalKey{text: r}, nil
}

func (k *keyboard) line(ctx context.Context, w *workspace) inputLine {
	restore, err := k.raw()
	if err != nil {
		return inputLine{end: true, err: err}
	}
	defer restore()
	fmt.Fprint(w.out, "\x1b[?2004h")
	defer fmt.Fprint(w.out, "\x1b[?2004l")
	var value []rune
	position, history := 0, len(k.history)
	draft := ""
	pasting := false
	for {
		key, err := k.key(ctx)
		if err != nil {
			return inputLine{end: true, err: err}
		}
		if key.name == "paste-start" {
			pasting = true
			continue
		}
		if key.name == "paste-end" {
			pasting = false
			w.redrawInput(value, position)
			continue
		}
		if pasting && key.name != "cancel" && key.name != "eof" {
			if key.name == "enter" {
				key = terminalKey{text: ' '}
			} else if key.name != "" {
				continue
			}
		}
		switch key.name {
		case "enter":
			text := string(value)
			if text != "" && (len(k.history) == 0 || k.history[len(k.history)-1] != text) {
				k.history = append(k.history, text)
				if len(k.history) > 100 {
					k.history = k.history[1:]
				}
			}
			fmt.Fprintln(w.out)
			return inputLine{text: text}
		case "cancel":
			fmt.Fprintln(w.out, "^C")
			return inputLine{}
		case "eof":
			if len(value) == 0 {
				return inputLine{end: true}
			}
			if position < len(value) {
				value = append(value[:position], value[position+1:]...)
			}
		case "left":
			position = max(0, position-1)
		case "right":
			position = min(len(value), position+1)
		case "home":
			position = 0
		case "end":
			position = len(value)
		case "backspace":
			if position > 0 {
				value = append(value[:position-1], value[position:]...)
				position--
			}
		case "delete":
			if position < len(value) {
				value = append(value[:position], value[position+1:]...)
			}
		case "kill-start":
			value = append([]rune{}, value[position:]...)
			position = 0
		case "kill-end":
			value = value[:position]
		case "kill-word":
			start := position
			for start > 0 && unicode.IsSpace(value[start-1]) {
				start--
			}
			for start > 0 && !unicode.IsSpace(value[start-1]) {
				start--
			}
			value = append(value[:start], value[position:]...)
			position = start
		case "up":
			if history == len(k.history) {
				draft = string(value)
			}
			if history > 0 {
				history--
				value = []rune(k.history[history])
				position = len(value)
			}
		case "down":
			if history < len(k.history) {
				history++
				if history == len(k.history) {
					value = []rune(draft)
				} else {
					value = []rune(k.history[history])
				}
				position = len(value)
			}
		case "":
			if len(string(value))+utf8.RuneLen(key.text) <= 16384 {
				value = append(value, 0)
				copy(value[position+1:], value[position:])
				value[position] = key.text
				position++
			}
		default:
			continue
		}
		if !pasting {
			w.redrawInput(value, position)
		}
	}
}

func (w *workspace) redrawInput(value []rune, position int) {
	width := max(8, w.columns()-8)
	left, used := position, 0
	for left > 0 {
		next := cellWidth(string(value[left-1]))
		if used+next > width {
			break
		}
		used += next
		left--
	}
	right := position
	for right < len(value) {
		next := cellWidth(string(value[right]))
		if used+next > width {
			break
		}
		used += next
		right++
	}
	before := ""
	if left > 0 {
		before = "‹ "
	}
	after := ""
	if right < len(value) {
		after = " ›"
	}
	fmt.Fprint(w.out, "\r\x1b[2K  "+w.paint("1;"+accent, "› ")+w.paint(muted, before)+string(value[left:right])+w.paint(muted, after))
	column := 4 + cellWidth(before) + cellWidth(string(value[left:position]))
	fmt.Fprintf(w.out, "\r\x1b[%dC", column)
}
