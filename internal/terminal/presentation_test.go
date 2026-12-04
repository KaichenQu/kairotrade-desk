package terminal

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
)

var ansiStyle = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func TestMarkdownStreamingSurvivesSplitMarkersAndChinese(t *testing.T) {
	input := "# 研究结论\n**重点**和 `AAPL`。\n- 检查风险\n> 核对原文\n```go\nfmt.Println(\"**literal**\")\n```\n下一段"
	render := func(chunkSize int) string {
		var out bytes.Buffer
		w := &workspace{out: &out, color: true}
		m := &markdownStream{w: w}
		for offset := 0; offset < len(input); offset += chunkSize {
			m.write(input[offset:min(len(input), offset+chunkSize)])
		}
		m.close()
		return out.String()
	}
	want := render(len(input))
	for _, size := range []int{1, 2, 3, 7, 17} {
		if got := render(size); got != want {
			t.Fatalf("chunk size %d changed rendering", size)
		}
	}
	plain := ansiStyle.ReplaceAllString(want, "")
	for _, text := range []string{"研究结论", "重点和 AAPL。", "• 检查风险", "│ 核对原文", `fmt.Println("**literal**")`, "下一段"} {
		if !strings.Contains(plain, text) {
			t.Fatalf("lost content %q: %s", text, plain)
		}
	}
}

func TestMarkdownStreamsImmediatelyAndRejectsTerminalControls(t *testing.T) {
	var out bytes.Buffer
	m := &markdownStream{w: &workspace{out: &out, color: true}}
	m.write("h")
	if !strings.Contains(out.String(), "h") {
		t.Fatal("buffered normal text instead of streaming")
	}
	m.write("ello\x1b[2J\x1b]52;clipboard;payload\x07\n")
	m.close()
	if strings.Contains(out.String(), "\x1b[2J") || strings.Contains(out.String(), "\x1b]") || strings.ContainsRune(out.String(), '\a') {
		t.Fatal("provider terminal control escaped")
	}
}

func TestTerminalLayoutCountsChineseCellsAndHonorsPlainOutput(t *testing.T) {
	for _, sample := range []struct {
		text  string
		width int
	}{{"AAPL", 4}, {"研究", 4}, {"e\u0301", 1}, {"(•‿•)", 5}} {
		if got := cellWidth(sample.text); got != sample.width {
			t.Fatalf("%q: %d", sample.text, got)
		}
	}
	for width := 0; width < 16; width++ {
		if got := fitCells("中文 research\n\x1b test", width); cellWidth(got) > width || strings.ContainsAny(got, "\x1b\n") {
			t.Fatal("invalid clipped line", width, got)
		}
	}
	var out, errOut bytes.Buffer
	w := &workspace{out: &out, errOut: &errOut, interactive: true, config: Config{Provider: "codex"}}
	w.banner("fixture", "personal")
	w.prompt()
	w.help()
	w.thinking(context.Background())()
	if strings.Contains(out.String()+errOut.String(), "\x1b") || !strings.Contains(out.String(), "/research AAPL") {
		t.Fatal("plain mode gained ANSI or lost research help")
	}
}

func TestRetiredRoleCommandsAreRejected(t *testing.T) {
	var out bytes.Buffer
	w := &workspace{out: &out}
	for _, command := range []string{"/agent", "/agent 7", "/agent risk", "/focus legacy focus"} {
		if err := w.command(context.Background(), command); err == nil {
			t.Fatal("retired command accepted", command)
		}
	}
	if out.Len() != 0 {
		t.Fatal("retired command displayed a selector", out.String())
	}
}
