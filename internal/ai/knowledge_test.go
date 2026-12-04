package ai

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"kairotrade/internal/core"
	"kairotrade/knowledge"
)

func TestKnowledgePromptsWithoutAttribution(t *testing.T) {
	forbidden := regexp.MustCompile(`(?im)^#{1,6}[^\n]*(?:\bSources\b|知识依据|来源)[^\n]*$`)
	check := func(name, contents string) {
		t.Helper()
		if match := forbidden.FindString(contents); match != "" {
			t.Errorf("%s contains attribution %q", name, match)
		}
	}
	files, err := fs.Glob(promptFiles, "prompts/*.txt")
	if err != nil || len(files) == 0 {
		t.Fatalf("list prompt files: %v (%d files)", err, len(files))
	}
	for _, name := range files {
		body, err := promptFiles.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		check(name, string(body))
	}
	research, _ := researchPrompt(ResearchInput{}, M{})
	check("research system", research)
	embedded, err := fs.Sub(knowledge.Files, "patrol-l1")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("embedded", func(t *testing.T) {
		s := New(&core.App{KnowledgeFS: embedded})
		if !s.app.KnowledgeReady() || s.signalKnowledge == "" || !strings.Contains(s.system, "交易者方程式") {
			t.Fatalf("embedded knowledge did not load: %v", s.knowledgeErr)
		}
		for _, lang := range []core.Language{core.English, core.Chinese} {
			check("chart system", s.chatSystemPrompt(nil, false, "", nil, "", lang))
			check("chat system", s.chatSystemPrompt(nil, true, "", nil, "", lang))
		}
		check("signal knowledge", s.signalKnowledge)
	})
	t.Run("directory", func(t *testing.T) {
		s := New(&core.App{Root: "../.."})
		if !s.app.KnowledgeReady() || !strings.Contains(s.system, "交易者方程式") {
			t.Fatalf("directory knowledge did not load: %v", s.knowledgeErr)
		}
		check("directory chart system", s.system)
	})
}
