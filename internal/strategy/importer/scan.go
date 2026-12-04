package importer

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"kairotrade/internal/core"
	"kairotrade/internal/strategy"
)

type token struct {
	text         string
	line, column int
	literal      bool
	value        string
	syntax       *statementSyntax
	offset       int
}
type statement []token

type scanResult struct {
	params       map[string]string
	indicators   map[string]bool
	defaults     map[string]any
	bindings     map[string]string
	aliases      map[string]string
	inputNames   map[string]string
	long, short  bool
	risk         bool
	title        string
	lines        int
	declared     map[string]bool
	statements   []statement
	expectedRisk *scannedRisk
	problems     []Problem
	work         *scanWork
}

// lex retains string boundaries but discards their contents, and skips comments.
func lex(script string, work *scanWork) ([]statement, error) {
	script = strings.ReplaceAll(script, "\r\n", "\n")
	var out []statement
	var current statement
	line, column := 1, 0
	delimiters := []rune{}
	stringLineBreak := false
	runes := []rune(script)
	for i := 0; i < len(runes); {
		work.check()
		c := runes[i]
		if c == '\n' {
			if len(delimiters) == 0 && len(current) > 0 {
				out = append(out, current)
				current = nil
			}
			line++
			column = 0
			i++
			continue
		}
		if unicode.IsSpace(c) {
			column++
			i++
			continue
		}
		if c == '/' && i+1 < len(runes) && runes[i+1] == '/' {
			for i < len(runes) && runes[i] != '\n' {
				work.check()
				i++
				column++
			}
			continue
		}
		if c == '/' && i+1 < len(runes) && runes[i+1] == '*' {
			return nil, fmt.Errorf("block comments are not Pine syntax")
		}
		t := token{line: line, column: column}
		start := i
		if c == '"' || c == '\'' {
			quote := c
			i++
			closed := false
			for i < len(runes) {
				work.check()
				stringLineBreak = stringLineBreak || runes[i] == '\n'
				if runes[i] == '\\' && i+1 < len(runes) {
					stringLineBreak = stringLineBreak || runes[i+1] == '\n'
					i += 2
					continue
				}
				if runes[i] == quote {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string")
			}
			t.value = string(runes[start+1 : i-1])
			t.literal = true
			t.text = "<string>"
		} else if unicode.IsLetter(c) || c == '_' {
			i++
			for i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '_' || runes[i] == '.') {
				work.check()
				i++
			}
			t.text = string(runes[start:i])
		} else if unicode.IsDigit(c) || c == '.' && i+1 < len(runes) && unicode.IsDigit(runes[i+1]) {
			i++
			for i < len(runes) && (unicode.IsDigit(runes[i]) || runes[i] == '.' || runes[i] == 'e' || runes[i] == 'E' || (runes[i] == '+' || runes[i] == '-') && (runes[i-1] == 'e' || runes[i-1] == 'E')) {
				work.check()
				i++
			}
			t.text = string(runes[start:i])
		} else {
			i++
			t.text = string(c)
			if i < len(runes) && (strings.ContainsRune("+-*/%", c) && runes[i] == '=' || c == ':' && runes[i] == '=' || c == '=' && runes[i] == '>' || c == '=' && runes[i] == '=' || c == '!' && runes[i] == '=' || c == '>' && runes[i] == '=' || c == '<' && runes[i] == '=') {
				t.text += string(runes[i])
				i++
			}
			if c == '(' || c == '[' {
				delimiters = append(delimiters, c)
			}
			if c == ')' || c == ']' {
				if len(delimiters) == 0 || c == ')' && delimiters[len(delimiters)-1] != '(' || c == ']' && delimiters[len(delimiters)-1] != '[' {
					return nil, fmt.Errorf("unbalanced delimiters")
				}
				delimiters = delimiters[:len(delimiters)-1]
			}
		}
		column += i - start
		current = append(current, t)
	}
	if len(delimiters) != 0 {
		return nil, fmt.Errorf("unbalanced delimiters")
	}
	if len(current) > 0 {
		out = append(out, current)
	}
	// Retain invalid literal values so title validation can reject their control
	// characters before reporting the general string syntax error.
	if stringLineBreak {
		return out, fmt.Errorf("newline in string")
	}
	for _, r := range script {
		work.check()
		if unicode.IsControl(r) && r != '\n' && r != '\t' || r == '\u2028' || r == '\u2029' {
			return out, fmt.Errorf("unsupported control character or line separator")
		}
	}
	return out, nil
}

func texts(s statement) string {
	work := s.work()
	parts := make([]string, len(s))
	for i, t := range s {
		work.check()
		parts[i] = t.text
	}
	return strings.Join(parts, " ")
}
func drawing(s statement) bool {
	if len(s) < 2 {
		return false
	}
	name := s[0].text
	return s[1].text == "(" && (name == "hline" || name == "plotcandle" || name == "plotbar" || name == "plot" || name == "plotshape" || name == "plotchar" || name == "plotarrow" || name == "bgcolor" || name == "barcolor" || name == "fill" || name == "alert" || name == "alertcondition" || strings.HasPrefix(name, "table.") || strings.HasPrefix(name, "line.") || strings.HasPrefix(name, "label.") || strings.HasPrefix(name, "box."))
}
func blockEnd(ss []statement, i int) int {
	work := statementWork(ss)
	j := i + 1
	for j < len(ss) && ss[j][0].column > ss[i][0].column {
		work.check()
		j++
	}
	return j
}
func visualState(s statement) bool {
	return len(s) > 5 && s[0].text == "var" && (s[1].text == "table" || s[1].text == "line" || s[1].text == "label" || s[1].text == "box") && s[3].text == "=" && drawing(s[4:])
}

func scanText(script string, work *scanWork) scanResult {
	r := scanResult{indicators: map[string]bool{}, params: map[string]string{}, defaults: map[string]any{}, inputNames: map[string]string{}, work: work}
	ss, err := lex(script, work)
	if err == nil {
		for _, s := range ss {
			work.check()
			indexStatement(s, work)
		}
	}
	for _, s := range ss {
		work.check()
		if len(s) > 1 && s[0].text == "strategy" && s[1].text == "(" {
			r.title = strategyTitle(s)
			if utf8.RuneCountInString(r.title) > 200 || strings.IndexFunc(r.title, func(r rune) bool {
				work.check()
				return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
			}) >= 0 {
				r.problems = []Problem{invalid("title_too_long", core.Copy("策略标题最多为 200 个 Unicode 字符，且不能包含控制字符。", "The strategy title must contain at most 200 Unicode characters and no control characters."))}
				return r
			}
			if err == nil && strings.TrimSpace(r.title) == "" {
				r.problems = []Problem{invalid("no_title", core.Copy("策略标题必须是非空字符串字面量。", "The strategy title must be a nonempty string literal."))}
				return r
			}
			break
		}
	}
	if err != nil {
		r.problems = []Problem{invalid("syntax", core.Copy("脚本的字符串、括号或行分隔符不符合语法。", "The script has unsupported syntax, strings, delimiters or line separators."))}
		return r
	}
	derived := 0
	signals := []statement{}
	_, allowed := strategy.Vocabulary()
	views, declared := scopes(ss)
	r.declared = declared
	r.statements = ss
	r.lines = strings.Count(strings.ReplaceAll(script, "\r\n", "\n"), "\n") + 1
	presentation := presentationStatements(ss)
	risk := analyzeRisk(ss, views, presentation)
	parser := bracketParser{statements: ss, views: views, risk: risk, cache: map[symbol]riskTerm{}}
	markBracketAliases(&parser)
	positionContexts := exitPositionSides(ss, views, presentation, risk.sides)

	seen := map[string]bool{}
	add := func(t token, construct string) {
		work.check()
		key := fmt.Sprintf("%d:%d:%s", t.line, t.column, construct)
		if !seen[key] {
			r.problems = append(r.problems, unsupported(construct, t.line))
			seen[key] = true
		}
	}
	for i, s := range ss {
		work.check()
		if !helperDeclaration(s) {
			continue
		}
		if reservedHelper(s[0].text, allowed) {
			add(s[0], s[0].text)
		}
		for j := i; j < blockEnd(ss, i); j++ {
			work.check()
			for k, t := range ss[j] {
				work.check()
				if orderCall(t.text) && k+1 < len(ss[j]) && ss[j][k+1].text == "(" {
					add(t, t.text)
				}
			}
		}
	}

	for si := 0; si < len(ss); si++ {
		work.check()
		s := ss[si]
		visible := views[si]
		signatureEnd := visible.signatureEnd
		if s[0].text == "if" {
			for i, t := range s {
				work.check()
				if t.text == "=" && i > 0 && !visible.labels[i-1] {
					add(s[i-1], s[i-1].text)
				}
			}
		}
		if d, ok := statementDeclaration(s); ok && !plainIdentifier(d.name) {
			add(s[d.index], d.name)
		}
		if presentation[si] {
			continue
		}
		signals = append(signals, s)
		for i, t := range s {
			work.check()
			if t.literal {
				continue
			}
			n := t.text
			if derivedCall(n) && i+1 < len(s) && s[i+1].text == "(" {
				derived++
				if derived > strategy.MaxIndicatorCalls {
					r.problems = []Problem{invalid("too_many_derived_calls", core.Copy("信号中的交叉与数学调用不能超过 256 个。", "Signals cannot contain more than 256 crossing and math calls."))}
					return r
				}
			}
			readView := readScope(visible, i, signatureEnd)
			if n == "strategy.position_size" && (!positionGuardSide(s, i, positionContexts[si], risk.negations[si][i])) {
				add(t, n)
			}
			if n == "strategy.position_avg_price" && !insideExitArguments(s, i) && !risk.declarations[si] {
				add(t, n)
			}
			if identifier(n) && (i+1 >= len(s) || s[i+1].text != "(") && !visibleName(n, readView) && !visible.binders[i] && !visible.labels[i] {
				add(t, n)
			}
			if identifier(n) && i+1 < len(s) && s[i+1].text == "(" && !knownCall(n, allowed) && !readView.helper(n) && !(i == 0 && helperDeclaration(s)) {
				add(t, n)
			}
			switch {
			case strings.HasPrefix(n, "request."), strings.HasPrefix(n, "timeframe."), strings.HasPrefix(n, "strategy.risk."):
				add(t, n)
			case (n == ":=" && (i == 0 || !lockedName(views[si], s[i-1].text, risk))) || n == "+=" || n == "-=" || n == "*=" || n == "/=" || n == "%=":
				add(t, "mutable state")
			case n == "%" || n == "^" || n == "&" || n == "|":
				add(t, n)
			case n == "for" || n == "while" || n == "type" || n == "method" || n == "import" || n == "export":
				add(t, n)
			case n == "array" || n == "matrix" || n == "map" || strings.HasPrefix(n, "array.") || strings.HasPrefix(n, "matrix.") || strings.HasPrefix(n, "map."):
				add(t, n)
			case n == "varip" || n == "var" && (len(s) < 3 || !risk.locked[symbol{si, s[2].text}]):
				add(t, n)
			case strings.HasPrefix(n, "ta."):
				kind := strings.TrimPrefix(n, "ta.")
				if derivedCall(n) {
					break
				}
				if _, ok := allowed[kind]; !ok {
					add(t, n)
				} else {
					r.indicators[kind] = true
				}
			case n == "[" && !inputOptions(s, i):
				// Only a literal history offset on a name is an engine expression.
				if i == 0 || s[i-1].text == "=" || i+2 >= len(s) || s[i+2].text != "]" {
					add(t, "array")
				} else if _, err := strconv.Atoi(s[i+1].text); err != nil || !historyBase(s, i, allowed) {
					add(t, "history offset")
				}
			case strings.HasPrefix(n, "strategy.") && !supportedStrategy(n):
				add(t, n)
			case strings.HasPrefix(n, "math.") && !derivedCall(n), strings.HasPrefix(n, "str."), strings.HasPrefix(n, "syminfo."), strings.HasPrefix(n, "barstate.") && n != "barstate.isconfirmed", n == "time" || n == "time_close" || n == "timenow":
				add(t, n)
			}
			if (n == "input.int" || n == "input.float" || n == "input.bool" || n == "input.string" || n == "input") && i+1 < len(s) && s[i+1].text == "(" {
				end := callEnd(s, i+1)
				args := arguments(s[i+2 : end])
				if n == "input.string" {
					options := inputOptionValues(args)
					count := 0
					if len(options) != 0 {
						x := options[0].syntax
						count = x.literals[options[0].offset+len(options)] - x.literals[options[0].offset]
					}
					if count > 2 {
						add(t, "input.string.options")
					}
				}

				def := statement(nil)
				if len(args) > 0 {
					def = args[0]
				}
				for _, arg := range args {
					work.check()
					if len(arg) > 2 && texts(arg[:2]) == "defval =" {
						def = arg[2:]
					}
				}
				name := fmt.Sprintf("input_%d_%d", t.line, t.column)
				label := n + " (line " + strconv.Itoa(t.line) + ")"
				if d, ok := statementDeclaration(s); ok && len(d.rhs) > 0 && &d.rhs[0] == &s[i] {
					name = d.name
					label = name
				}
				r.inputNames[name] = label
				if _, exists := r.params[name]; exists {
					add(t, "input name reused")
					continue
				}
				if value, ok := numeric(def); ok && (n == "input.int" || n == "input.float" || n == "input") {
					r.params[name] = "number"
					r.defaults[name] = value
				} else if len(def) == 1 && (n == "input.bool" || n == "input") && (def[0].text == "true" || def[0].text == "false") {
					r.params[name] = "boolean"
					r.defaults[name] = def[0].text == "true"
				} else if len(def) == 1 && def[0].literal && (n == "input.string" || n == "input") {
					// The boolean selects the default string branch when true.
					r.params[name] = "boolean"
					r.defaults[name] = true
				} else {
					add(t, "input default")
				}
			}
			if n == "strategy" || n == "strategy.entry" || n == "strategy.order" || n == "strategy.exit" || n == "strategy.close" {
				if i+1 >= len(s) || s[i+1].text != "(" {
					continue
				}
				end := callEnd(s, i+1)
				args := arguments(s[i+2 : end])
				if n == "strategy.exit" {
					for _, leg := range invalidBracketLegs(&parser, si, args) {
						work.check()
						add(t, "strategy.exit."+leg)
					}
				}
				named := map[string]bool{}
				for ai, arg := range args {
					work.check()
					if n == "strategy.exit" && len(arg) > 2 && (arg[0].text == "stop" || arg[0].text == "limit") && arg[1].text == "=" {
						r.risk = true
					}
					if len(arg) > 2 && arg[1].text == "=" {
						key := arg[0].text
						if named[key] {
							add(t, n+"."+key)
						}
						named[key] = true
						if !strategyArgument(n, key) || key == "qty" || key == "qty_percent" || key == "default_qty_type" || key == "default_qty_value" || key == "pyramiding" && texts(arg[2:]) != "0" || key == "process_orders_on_close" && texts(arg[2:]) != "false" || key == "calc_on_every_tick" && texts(arg[2:]) != "false" || key == "calc_on_order_fills" && texts(arg[2:]) != "false" || key == "stop" && n != "strategy.exit" || key == "limit" && n != "strategy.exit" {
							add(arg[0], n+"."+key)
						}
					} else if n == "strategy" && ai >= 3 {
						add(t, "strategy.positional_argument")
					} else if (n == "strategy.entry" || n == "strategy.order") && ai >= 2 || n == "strategy.close" && ai >= 1 || n == "strategy.exit" && ai >= 2 {
						add(t, n+".positional_size")
					}
				}
				if n == "strategy.order" {
					add(t, n)
				}
				if n == "strategy.entry" {
					direction := ""
					for ai, arg := range args {
						work.check()
						if ai == 1 && len(arg) == 1 {
							direction = arg[0].text
						}
						if len(arg) == 3 && texts(arg[:2]) == "direction =" {
							direction = arg[2].text
						}
					}
					if direction == "strategy.long" {
						r.long = true
					} else if direction == "strategy.short" {
						r.short = true
					} else {
						add(t, "strategy.entry.direction")
					}
				}
			}
		}
	}
	if r.risk {
		var problems []Problem
		r.expectedRisk, problems = deriveRisk(&parser)
		r.problems = append(r.problems, problems...)
	}
	normalizeParams(&r)
	bindDerivedArguments(signals, r.aliases)
	if len(r.problems) == 0 && len(r.params) > 64 {
		r.problems = []Problem{invalid("too_many_inputs", core.Copy("脚本输入参数不能超过 64 个。", "The script cannot have more than 64 inputs."))}
	}
	if len(r.problems) == 0 && strings.TrimSpace(r.title) == "" {
		r.problems = []Problem{invalid("no_title", core.Copy("策略标题必须是非空字符串字面量。", "The strategy title must be a nonempty string literal."))}
	}
	if len(r.problems) == 0 && !r.long && !r.short {
		r.problems = []Problem{invalid("no_entry", core.Copy("脚本必须包含做多或做空入场。", "The script must contain a long or short entry."))}
	}
	r.problems = deduplicate(r.problems)
	return r
}
func numeric(s statement) (float64, bool) {
	if len(s) == 3 && texts(s[:2]) == "defval =" {
		s = s[2:]
	}
	if len(s) > 2 {
		return 0, false
	}
	text := texts(s)
	if len(s) == 2 && (s[0].text == "-" || s[0].text == "+") {
		text = s[0].text + s[1].text
	}
	n, err := strconv.ParseFloat(text, 64)
	return n, err == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
}
func callEnd(s statement, open int) int {
	work := s.work()
	if s[open].syntax != nil {
		end := s[open].syntax.pairs[s[open].offset] - s[0].offset
		if end >= open && end < len(s) {
			return end
		}
		return len(s)
	}
	depth := 0
	for i := open; i < len(s); i++ {
		work.check()
		if s[i].text == "(" {
			depth++
		}
		if s[i].text == ")" {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}
func arguments(s statement) []statement {
	work := s.work()
	if len(s) != 0 && s[0].syntax != nil && s[0].offset > 0 {
		x, open := s[0].syntax, s[0].offset-1
		if x.pairs[open] == s[0].offset+len(s) {
			if cached, found := x.arguments[open]; found {
				return cached
			}
		}
	}
	var args []statement
	start, depth := 0, 0
	for i, t := range s {
		work.check()
		if t.text == "(" || t.text == "[" {
			depth++
		}
		if t.text == ")" || t.text == "]" {
			depth--
		}
		if t.text == "," && depth == 0 {
			args = append(args, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		args = append(args, s[start:])
	}
	return args
}

func inputOptionValues(args []statement) statement {
	work := statementWork(args)
	for _, arg := range args {
		work.check()
		if len(arg) > 2 && texts(arg[:2]) == "options =" {
			return arg[2:]
		}
	}
	if len(args) > 2 && len(args[2]) > 0 && args[2][0].text == "[" {
		return args[2]
	}
	return nil
}
func inputOptions(s statement, index int) bool {
	return s[0].syntax.options[s[index].offset]
}

func visualFormatting(ss []statement, i int) bool {
	work := statementWork(ss)
	s := ss[i]
	if len(s) < 3 || s[1].text != "=" {
		return false
	}
	formatting := drawing(s[2:])
	for _, t := range s[2:] {
		work.check()
		if strings.HasPrefix(t.text, "str.") {
			formatting = true
		}
	}
	if !formatting {
		return false
	}
	for j, other := range ss {
		work.check()
		if j == i || drawing(other) {
			continue
		}
		for _, t := range other {
			work.check()
			if t.text == s[0].text {
				return false
			}
		}
	}
	return true
}

func supportedStrategy(name string) bool {
	switch name {
	case "strategy.entry", "strategy.order", "strategy.exit", "strategy.close", "strategy.long", "strategy.short", "strategy.position_size", "strategy.position_avg_price", "strategy.commission.percent":
		return true
	default:
		return false
	}
}

// Presentation-only islast blocks use scoped declarations and pure guards;
// assignments to existing state or any strategy command disqualify the block.
func visualBlock(ss []statement, i int) bool {
	work := statementWork(ss)
	end := blockEnd(ss, i)
	hasDrawing := false
	for j := i + 1; j < end; j++ {
		work.check()
		s := ss[j]
		if drawing(s) {
			hasDrawing = true
			continue
		}
		if s[0].text == "if" || texts(s) == "else" {
			continue
		}
		if len(s) == 6 && s[0].text == "for" && s[2].text == "=" && s[4].text == "to" {
			if _, err := strconv.Atoi(s[3].text); err != nil {
				return false
			}
			if _, err := strconv.Atoi(s[5].text); err != nil {
				return false
			}
			continue
		}
		if len(s) < 3 || s[1].text != "=" {
			return false
		}
		for _, t := range s {
			work.check()
			if strings.HasPrefix(t.text, "strategy.") || t.text == ":=" {
				return false
			}
		}
	}
	return hasDrawing
}

func knownCall(name string, indicators map[string]int) bool {
	if derivedCall(name) {
		return true
	}
	if strings.HasPrefix(name, "ta.") {
		_, ok := indicators[strings.TrimPrefix(name, "ta.")]
		return ok
	}
	switch name {
	case "and", "or", "not", "if", "strategy", "strategy.entry", "strategy.order", "strategy.exit", "strategy.close", "input", "input.int", "input.float", "input.bool", "input.string", "na", "color.new":
		return true
	default:
		return false
	}
}

func strategyArgument(call, key string) bool {
	switch call {
	case "strategy":
		switch key {
		case "title", "shorttitle", "overlay", "pyramiding", "initial_capital", "commission_type", "commission_value", "process_orders_on_close", "calc_on_every_tick", "calc_on_order_fills":
			return true
		}
	case "strategy.entry", "strategy.order":
		switch key {
		case "id", "direction", "comment", "alert_message", "disable_alert":
			return true
		}
	case "strategy.exit":
		switch key {
		case "id", "from_entry", "stop", "limit", "comment", "comment_profit", "comment_loss", "alert_message", "disable_alert":
			return true
		}
	case "strategy.close":
		switch key {
		case "id", "comment", "alert_message", "disable_alert":
			return true
		}
	}
	return false
}

func normalizeNames(names []string, work *scanWork) map[string]string {
	sort.Strings(names)
	used := map[string]bool{}
	for _, name := range names {
		work.check()
		if strategy.ValidName(name) {
			used[name] = true
		}
	}
	bindings := map[string]string{}
	for _, name := range names {
		work.check()
		target := name
		if !strategy.ValidName(name) {
			var clean strings.Builder
			for _, c := range name {
				work.check()
				if c > 127 || !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
					clean.WriteByte('_')
				} else {
					clean.WriteRune(c)
				}
			}
			base := "input_" + clean.String()
			target = base
			for suffix := 2; used[target]; suffix++ {
				work.check()
				target = fmt.Sprintf("%s_%d", base, suffix)
			}
		}
		used[target] = true
		bindings[name] = target
	}
	return bindings
}

func normalizeParams(r *scanResult) {
	unique := map[string]bool{}
	for name := range r.declared {
		r.work.check()
		unique[name] = true
	}
	for name := range r.params {
		r.work.check()
		unique[name] = true
	}
	names := make([]string, 0, len(unique))
	for name := range unique {
		r.work.check()
		names = append(names, name)
	}
	aliases := normalizeNames(names, r.work)
	params, defaults, inputNames, bindings := map[string]string{}, map[string]any{}, map[string]string{}, map[string]string{}
	for name, kind := range r.params {
		r.work.check()
		target := aliases[name]
		bindings[name] = target
		params[target] = kind
		defaults[target] = r.defaults[name]
		inputNames[target] = r.inputNames[name]
	}
	r.params, r.defaults, r.bindings, r.inputNames, r.aliases = params, defaults, bindings, inputNames, aliases
}

func identifier(name string) bool {
	if name == "" {
		return false
	}
	first := []rune(name)[0]
	return unicode.IsLetter(first) || first == '_'
}

func helperDeclaration(s statement) bool {
	if len(s) < 4 || s[0].column != 0 || !identifier(s[0].text) || s[1].text != "(" || strings.Contains(s[0].text, ".") {
		return false
	}
	end := callEnd(s, 1)
	return end+1 < len(s) && s[end+1].text == "=>"
}

func bareName(name string, declared map[string]bool) bool {
	if declared[name] || supportedStrategy(name) {
		return true
	}
	switch name {
	case "open", "high", "low", "close", "volume", "hl2", "hlc3", "ohlc4", "hlcc4", "if", "else", "and", "or", "not", "true", "false", "na", "var", "varip", "switch", "for", "while", "to", "by", "type", "method", "import", "export", "float", "int", "bool", "string", "color", "table", "line", "label", "box", "array", "matrix", "map", "barstate.isconfirmed":
		return true
	}
	for _, prefix := range []string{"color.", "shape.", "location.", "size.", "position.", "format.", "scale.", "display.", "xloc.", "yloc.", "extend.", "text.", "plot.", "line.style_", "label.style_"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func orderCall(name string) bool {
	return name == "strategy.entry" || name == "strategy.exit" || name == "strategy.close" || name == "strategy.order"
}

func stringValue(raw string) string {
	var out strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			i++
			switch raw[i] {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			case 'r':
				out.WriteByte('\r')
			default:
				out.WriteByte(raw[i])
			}
		} else {
			out.WriteByte(raw[i])
		}
	}
	return out.String()
}

func derivedCall(name string) bool {
	switch name {
	case "ta.crossover", "ta.crossunder", "ta.cross", "math.abs", "math.max", "math.min":
		return true
	}
	return false
}
func reservedHelper(name string, indicators map[string]int) bool {
	if knownCall(name, indicators) || drawing(statement{{text: name}, {text: "("}}) {
		return true
	}
	if _, ok := indicators[name]; ok {
		return true
	}
	if derivedCall("ta."+name) || derivedCall("math."+name) {
		return true
	}
	switch name {
	case "nz", "na", "fixnan", "tostring", "stdev", "macd", "log", "float", "int", "bool", "string":
		return true
	}
	return false
}
func strategyTitle(s statement) string {
	work := s.work()
	args := arguments(s[2:callEnd(s, 1)])
	for _, arg := range args {
		work.check()
		if len(arg) > 1 && texts(arg[:2]) == "title =" {
			if len(arg) == 3 && arg[2].literal {
				return stringValue(arg[2].value)
			}
			return ""
		}
	}
	for _, arg := range args {
		work.check()
		if len(arg) > 1 && arg[1].text == "=" {
			continue
		}
		if len(arg) == 1 && arg[0].literal {
			return stringValue(arg[0].value)
		}
		return ""
	}
	return ""
}
func lockedName(view scopeView, name string, risk riskScan) bool {
	id, ok := resolve(view, name)
	return ok && risk.locked[id]
}

func visibleName(name string, view scopeView) bool {
	if b, ok := view.lookup(name); ok && !b.helper {
		return true
	}
	return bareName(name, nil)
}

func historyBase(s statement, bracket int, indicators map[string]int) bool {
	if bracket == 0 {
		return false
	}
	if identifier(s[bracket-1].text) && !s[bracket-1].literal {
		return true
	}
	if s[bracket-1].text != ")" {
		return false
	}
	open := s[bracket-1].syntax.pairs[s[bracket-1].offset] - s[0].offset
	if open <= 0 {
		return false
	}
	name := s[open-1].text
	_, indicator := indicators[strings.TrimPrefix(name, "ta.")]
	return indicator && strings.HasPrefix(name, "ta.") || name == "math.abs" || name == "math.max" || name == "math.min"
}

func presentationStatements(ss []statement) map[int]bool {
	work := statementWork(ss)
	ignored := map[int]bool{}
	for i := 0; i < len(ss); i++ {
		work.check()
		s := ss[i]
		end := i + 1
		visual := drawing(s) || visualState(s) || visualFormatting(ss, i)
		if texts(s) == "if barstate.islast" && visualBlock(ss, i) {
			visual, end = true, blockEnd(ss, i)
		}
		if s[0].text == "for" && len(s) == 6 && s[2].text == "=" && s[4].text == "to" {
			_, a := strconv.Atoi(s[3].text)
			_, b := strconv.Atoi(s[5].text)
			end = blockEnd(ss, i)
			visual = end > i+1 && a == nil && b == nil
			for j := i + 1; j < end; j++ {
				work.check()
				visual = visual && drawing(ss[j])
			}
		}
		if visual {
			for j := i; j < end; j++ {
				work.check()
				ignored[j] = true
			}
			i = end - 1
		}
	}
	return ignored
}
