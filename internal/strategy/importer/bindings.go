package importer

import (
	"fmt"
	"strings"

	"kairotrade/internal/strategy"
)

func expressionKey(expression statement) string {
	first, last := expression[0], expression[len(expression)-1]
	return fmt.Sprintf("expression@%d:%d-%d:%d", first.line, first.column, last.line, last.column)
}

// Derived calls reuse arguments; name anonymous series before expanding them.
// Keep these separate from params; no model-selected text enters the allow-list.
func bindDerivedArguments(ss []statement, aliases map[string]string) {
	work := statementWork(ss)
	_, indicators := strategy.Vocabulary()
	used := map[string]bool{}
	for _, target := range aliases {
		work.check()
		used[target] = true
	}
	bind := func(expression statement) {
		work.check()
		first := expression[0]
		key := expressionKey(expression)
		if aliases[key] != "" {
			return
		}
		base := fmt.Sprintf("expr_%d_%d", first.line, first.column)
		name := base + "_c1"
		for suffix := 2; used[name]; suffix++ {
			work.check()
			name = fmt.Sprintf("%s_c%d", base, suffix)
		}
		aliases[key] = name
		used[name] = true
	}
	for _, s := range ss {
		work.check()
		for i, t := range s {
			work.check()
			_, indicator := indicators[strings.TrimPrefix(t.text, "ta.")]
			if i+1 >= len(s) || s[i+1].text != "(" || !derivedCall(t.text) && !(indicator && strings.HasPrefix(t.text, "ta.")) {
				continue
			}
			// A result binding also lets inline math split at the schema depth limit.
			end := callEnd(s, i+1)
			history := strings.HasPrefix(t.text, "ta.") && end+1 < len(s) && s[end+1].text == "["
			if history || t.text == "math.abs" || t.text == "math.max" || t.text == "math.min" {
				bind(s[i : end+1])
			}
			if !derivedCall(t.text) {
				continue
			}
			for _, arg := range arguments(s[i+2 : callEnd(s, i+1)]) {
				work.check()
				if len(arg) > 2 && arg[1].text == "=" {
					arg = arg[2:]
				}
				if len(arg) == 0 || len(arg) == 1 && identifier(arg[0].text) && !arg[0].literal {
					continue
				}
				bind(arg)
			}
		}
	}
}
