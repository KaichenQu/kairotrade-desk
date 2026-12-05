package strategy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	MaxDocumentBytes = 64 * 1024
	// jsonb expands float64 exponents and inserts whitespace. The canonical
	// document limit remains 64 KiB; this bounds only the encoded input.
	maxRawDocumentBytes = 512 * 1024
	MaxIndicatorLength  = 1000
	MaxIndicatorCalls   = 256
)

type Expr = any

type Source struct {
	URL       string `json:"url"`
	Commit    string `json:"commit"`
	Path      string `json:"path"`
	Author    string `json:"author"`
	License   string `json:"license"`
	Copyright string `json:"copyright,omitempty"`
}
type Series struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Expr Expr   `json:"expr"`
}
type Side struct {
	Entry Expr `json:"entry"`
	Exit  Expr `json:"exit"`
}
type Risk struct {
	ATR            string `json:"atr"`
	StopMultiplier Expr   `json:"stop_multiplier"`
	RewardRisk     Expr   `json:"reward_risk"`
	Enabled        Expr   `json:"enabled,omitempty"`
	RelockOnSignal Expr   `json:"relock_on_signal,omitempty"`
}
type Definition struct {
	Version   int             `json:"version"`
	Name      string          `json:"name"`
	Timeframe string          `json:"timeframe"`
	Source    Source          `json:"source"`
	Params    map[string]Expr `json:"params"`
	Series    []Series        `json:"series"`
	Long      *Side           `json:"long,omitempty"`
	Short     *Side           `json:"short,omitempty"`
	Risk      *Risk           `json:"risk,omitempty"`
	problems  []Problem
}
type Problem struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}
type Validation struct {
	Problems []Problem `json:"problems"`
	Warmup   int       `json:"warmup"`
	Stable   int       `json:"stable"`
}

func (v Validation) OK() bool { return len(v.Problems) == 0 }
func (v Validation) Error() string {
	parts := make([]string, len(v.Problems))
	for i, p := range v.Problems {
		parts[i] = p.Path + ": " + p.Reason
	}
	return strings.Join(parts, "; ")
}

// Decode parses untrusted JSON with size and strict object-field checks. Schema
// problems are accumulated in the returned definition and exposed by Validate.
func Decode(data []byte) (Definition, error) {
	var d Definition
	if len(data) > maxRawDocumentBytes {
		return d, fmt.Errorf("encoded document exceeds 512 KB")
	}
	if err := rejectDuplicateKeys(data); err != nil {
		return d, err
	}
	// Use a distinct wire type so Definition.UnmarshalJSON shares this strict
	// path without recursively invoking itself.
	type wireDefinition Definition
	var wire wireDefinition
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&wire); err != nil {
		return d, err
	}
	d = Definition(wire)
	canonical, err := json.Marshal(d)
	if err != nil || len(canonical) > MaxDocumentBytes {
		return d, fmt.Errorf("document exceeds 64 KB")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return d, fmt.Errorf("expected one JSON object")
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		return d, fmt.Errorf("expected JSON object")
	}
	checkObject := func(obj map[string]json.RawMessage, path string, allowed string) {
		allowedFields := map[string]bool{}
		for _, field := range strings.Fields(allowed) {
			allowedFields[field] = true
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !allowedFields[k] {
				d.problems = append(d.problems, Problem{path + "." + k, "unknown field"})
			}
		}
	}
	checkFields := func(raw json.RawMessage, path string, allowed string) {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) == nil {
			checkObject(obj, path, allowed)
		}
	}
	// top already holds data parsed as an object; parsing data again cost a full pass.
	checkObject(top, "$", "version name timeframe source params series long short risk")
	checkFields(top["source"], "source", "url commit path author license copyright")
	for _, key := range []string{"long", "short"} {
		checkFields(top[key], key, "entry exit")
	}
	checkFields(top["risk"], "risk", "atr stop_multiplier reward_risk enabled relock_on_signal")
	var series []json.RawMessage
	_ = json.Unmarshal(top["series"], &series)
	for i, raw := range series {
		checkFields(raw, fmt.Sprintf("series[%d]", i), "name type expr")
	}
	return d, nil
}

// rejectDuplicateKeys walks tokens before any object is collapsed into a map.
func rejectDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var consume func() error
	consume = func() error {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		delimiter, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		if delimiter == '{' {
			keys := map[string]bool{}
			for dec.More() {
				key, err := dec.Token()
				if err != nil {
					return err
				}
				name := key.(string)
				if keys[name] {
					return fmt.Errorf("duplicate JSON key %q", name)
				}
				keys[name] = true
				if err := consume(); err != nil {
					return err
				}
			}
		} else if delimiter == '[' {
			for dec.More() {
				if err := consume(); err != nil {
					return err
				}
			}
		}
		_, err = dec.Token()
		return err
	}
	return consume()
}

// UnmarshalJSON preserves Decode's size limit and schema diagnostics even when
// callers use encoding/json directly. Validate still accumulates all problems.
func (d *Definition) UnmarshalJSON(data []byte) error {
	parsed, err := Decode(data)
	if err == nil {
		*d = parsed
	}
	return err
}

var namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var prices = map[string]bool{"open": true, "high": true, "low": true, "close": true, "volume": true}
var indicatorArities = map[string]int{"ema": 2, "sma": 2, "rma": 2, "rsi": 2, "atr": 1, "highest": 2, "lowest": 2}
var arities = func() map[string]int {
	a := map[string]int{"+": 2, "-": 2, "*": 2, "/": 2, ">": 2, ">=": 2, "<": 2, "<=": 2, "==": 2, "!=": 2, "and": 2, "or": 2, "not": 1, "if": 3, "prev": 2, "na": 1, "abs": 1, "max": 2, "min": 2}
	for name, arity := range indicatorArities {
		a[name] = arity
	}
	return a
}()

// Vocabulary returns independent copies of the engine's operator and indicator
// arities for structured-output schemas and Pine import checks.
func Vocabulary() (operators, indicators map[string]int) {
	operators, indicators = map[string]int{}, map[string]int{}
	for name, arity := range arities {
		operators[name] = arity
	}
	for name, arity := range indicatorArities {
		indicators[name] = arity
	}
	return
}

// ValidName checks lexical and reserved-name rules. Definition-level uniqueness
// is still checked by Validate.
func ValidName(name string) bool { return namePattern.MatchString(name) && !reservedName(name) }

func reservedName(name string) bool {
	lower := strings.ToLower(name)
	_, operator := arities[lower]
	// Numeric operator names remain valid v1 data names: prefix-array
	// operators and string references are unambiguous.
	operator = operator && lower != "abs" && lower != "max" && lower != "min"
	return lower == "true" || lower == "false" || lower == "nan" || lower == "inf" || lower == "infinity" || prices[lower] || operator
}

func number(x any) (float64, bool) {
	n, ok := x.(float64)
	return n, ok && !math.IsNaN(n) && !math.IsInf(n, 0)
}
func literalType(x any) string {
	if _, ok := number(x); ok {
		return "number"
	}
	if _, ok := x.(bool); ok {
		return "boolean"
	}
	return ""
}
func static(d Definition, x Expr) Expr {
	if s, ok := x.(string); ok {
		return d.Params[s]
	}
	return x
}
func integer(x any) bool {
	n, ok := number(x)
	return ok && n > 0 && n == math.Trunc(n) && n < float64(int(^uint(0)>>1))
}

// Validate checks all expressions, even after unrelated failures. Definitions
// constructed in Go use JSON numeric values (float64), just like Decode.
func Validate(d Definition) Validation {
	v := Validation{Problems: append([]Problem(nil), d.problems...)}
	add := func(p, r string) { v.Problems = append(v.Problems, Problem{p, r}) }
	raw, err := json.Marshal(d)
	if err != nil {
		add("$", "not JSON: "+err.Error())
		return v
	}
	if len(raw) > MaxDocumentBytes {
		add("$", "document exceeds 64 KB")
	}
	if d.Version != 1 {
		add("version", "must be 1")
	}
	if strings.TrimSpace(d.Name) == "" {
		add("name", "required")
	}
	if strings.ContainsRune(d.Name, 0) || utf8.RuneCountInString(d.Name) > 200 {
		add("name", "must contain at most 200 characters and no NUL")
	}
	if d.Timeframe != "30m" {
		add("timeframe", "only 30m is supported")
	}
	// Pasted strategies may have no provenance metadata; supplied URLs remain HTTPS-only.
	if d.Source.URL != "" && !strings.HasPrefix(d.Source.URL, "https://") {
		add("source.url", "must start with https://")
	}
	if len(d.Series) > 64 {
		add("series", "more than 64 series")
	}
	types := map[string]string{}
	index := map[string]int{}
	for p := range prices {
		types[p] = "number"
	}
	keys := make([]string, 0, len(d.Params))
	for k := range d.Params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	declare := func(n, t, p string) {
		if !namePattern.MatchString(n) {
			add(p, "invalid name")
		}
		if reservedName(n) {
			add(p, "reserved name "+n)
		}
		if _, ok := types[n]; ok {
			add(p, "duplicate or reserved name")
		}
		types[n] = t
	}
	for _, k := range keys {
		t := literalType(d.Params[k])
		if t == "" {
			add("params."+k, "must be a finite number or boolean")
		}
		declare(k, t, "params."+k)
	}
	for i, s := range d.Series {
		p := fmt.Sprintf("series[%d]", i)
		if s.Type != "number" && s.Type != "boolean" {
			add(p+".type", "must be number or boolean")
		}
		declare(s.Name, s.Type, p+".name")
		index[s.Name] = i
	}
	indicators, longestRecursive := 0, 0
	deps := make(map[string][]string)
	var walk func(Expr, string, int, *int, string) string
	walk = func(x Expr, p string, depth int, nodes *int, owner string) string {
		*nodes++
		if depth > 32 || *nodes > 200 {
			return ""
		}
		if t := literalType(x); t != "" {
			return t
		}
		if n, ok := x.(string); ok {
			t, exists := types[n]
			if !exists {
				add(p, "undeclared name "+n)
			}
			if _, ok := index[n]; ok && owner != "" {
				deps[owner] = append(deps[owner], n)
				if index[n] >= index[owner] {
					add(p, "current reference must name an earlier series")
				}
			}
			return t
		}
		a, ok := x.([]any)
		if !ok || len(a) == 0 {
			add(p, "expected literal, name or prefix array")
			return ""
		}
		op, ok := a[0].(string)
		arity, known := arities[op]
		if !ok || !known {
			add(p, "unknown operator")
			return ""
		}
		if len(a) != arity+1 {
			add(p, "wrong arity for "+op)
			return ""
		}
		expect := func(x Expr, t string, i int) string {
			actual := walk(x, fmt.Sprintf("%s[%d]", p, i), depth+1, nodes, owner)
			if actual != "" && actual != t {
				add(p, "type mismatch: expected "+t+", got "+actual)
			}
			return actual
		}
		if op == "prev" {
			n, ok := a[1].(string)
			if !ok {
				add(p, "prev requires a name")
			}
			t, exists := types[n]
			if !exists {
				add(p, "undeclared name "+n)
			}
			offset, valid := number(a[2])
			if !valid || !integer(a[2]) || offset > 500 {
				add(p, "prev offset must be a literal positive integer at most 500")
			}
			return t
		}
		if _, indicator := indicatorArities[op]; indicator {
			indicators++

			if op != "atr" {
				expect(a[1], "number", 1)
			}
			l := a[len(a)-1]
			length := static(d, l)
			if n, ok := number(length); ok && n > MaxIndicatorLength {
				path := p
				if name, ok := l.(string); ok {
					path = "params." + name
				}
				add(path, "indicator length exceeds 1000")
			}
			if integer(length) && (op == "ema" || op == "rma" || op == "rsi" || op == "atr") {
				n := length.(float64)
				if n <= MaxIndicatorLength {
					longestRecursive = max(longestRecursive, int(n))
				}
			}

			if !integer(static(d, l)) || (literalType(l) != "number" && func() bool { _, ok := l.(string); return !ok }()) {
				add(p, "length must be a positive integer literal or param")
			}
			return "number"
		}
		switch op {
		case "if":
			expect(a[1], "boolean", 1)
			t := walk(a[2], p+"[2]", depth+1, nodes, owner)
			u := walk(a[3], p+"[3]", depth+1, nodes, owner)
			if t != "" && u != "" && t != u {
				add(p, "if branches have type mismatch")
			}
			return t
		case "and", "or", "not":
			for i := 1; i < len(a); i++ {
				expect(a[i], "boolean", i)
			}
			return "boolean"
		case "na":
			expect(a[1], "number", 1)
			return "boolean"
		case "==", "!=":
			t := walk(a[1], p+"[1]", depth+1, nodes, owner)
			u := walk(a[2], p+"[2]", depth+1, nodes, owner)
			if t != "" && u != "" && t != u {
				add(p, "comparison type mismatch")
			}
			return "boolean"
		default:
			for i := 1; i < len(a); i++ {
				expect(a[i], "number", i)
			}
			if op == ">" || op == ">=" || op == "<" || op == "<=" {
				return "boolean"
			}
			return "number"
		}
	}
	check := func(x Expr, p, t, owner string) {
		count, deepest := 0, 0
		var measure func(Expr, int)
		measure = func(x Expr, depth int) {
			count++
			deepest = max(deepest, depth)
			if depth > 32 || count > 200 {
				return
			}
			if a, ok := x.([]any); ok && len(a) > 0 {
				for _, child := range a[1:] {
					measure(child, depth+1)
				}
			}
		}
		measure(x, 1)
		if deepest > 32 {
			add(p, "expression depth exceeds 32")
		}
		if count > 200 {
			add(p, "expression has more than 200 nodes")
		}
		n := 0
		actual := walk(x, p, 1, &n, owner)
		if actual != "" && actual != t {
			add(p, "type mismatch: expected "+t+", got "+actual)
		}
	}
	for i, s := range d.Series {
		check(s.Expr, fmt.Sprintf("series[%d].expr", i), s.Type, s.Name)
	}
	for _, side := range []struct {
		name string
		side *Side
	}{{"long", d.Long}, {"short", d.Short}} {
		if side.side != nil {
			check(side.side.Entry, side.name+".entry", "boolean", "")
			check(side.side.Exit, side.name+".exit", "boolean", "")
		}
	}
	if indicators > MaxIndicatorCalls {
		add("$", "more than 256 indicator calls")
	}
	state := map[string]int{}
	var visit func(string)
	visit = func(n string) {
		if state[n] == 1 {
			add("series."+n, "reference cycle")
			return
		}
		if state[n] == 2 {
			return
		}
		state[n] = 1
		for _, dep := range deps[n] {
			visit(dep)
		}
		state[n] = 2
	}
	for _, s := range d.Series {
		visit(s.Name)
	}
	if r := d.Risk; r != nil {
		if _, ok := index[r.ATR]; !ok || types[r.ATR] != "number" {
			add("risk.atr", "must name a numeric series")
		}
		for _, f := range []struct {
			p string
			x Expr
		}{{"stop_multiplier", r.StopMultiplier}, {"reward_risk", r.RewardRisk}} {
			n, ok := number(static(d, f.x))
			if !ok || n <= 0 {
				add("risk."+f.p, "must be a positive numeric literal or param")
			}
		}
		for _, flag := range []struct {
			name  string
			value Expr
		}{{"enabled", r.Enabled}, {"relock_on_signal", r.RelockOnSignal}} {
			if flag.value != nil {
				if _, ok := static(d, flag.value).(bool); !ok {
					add("risk."+flag.name, "must be a boolean literal or param")
				}
			}
		}
	}
	if v.OK() {
		v.Warmup = warmup(d)
		v.Stable = v.Warmup + 4*longestRecursive
	}
	return v
}

func warmup(d Definition) int {
	series := map[string]Expr{}
	for _, s := range d.Series {
		series[s.Name] = s.Expr
	}
	active := map[string]bool{}
	memo := map[string]int{}
	plus := func(a, b int) int {
		limit := int(^uint(0) >> 1)
		if a > limit-b {
			return limit
		}
		return a + b
	}
	var calc func(Expr) int
	calc = func(x Expr) int {
		if name, ok := x.(string); ok {
			e, ok := series[name]
			if !ok {
				return 0
			}
			if active[name] {
				return 0
			}
			if w, ok := memo[name]; ok {
				return w
			}
			active[name] = true
			w := calc(e)
			active[name] = false
			memo[name] = w
			return w
		}
		a, ok := x.([]any)
		if !ok {
			return 0
		}
		op := a[0].(string)
		if op == "if" {
			if condition, ok := static(d, a[1]).(bool); ok {
				if condition {
					return calc(a[2])
				}
				return calc(a[3])
			}
		}
		if op == "prev" {
			return plus(calc(a[1]), int(a[2].(float64)))
		}
		if op == "atr" {
			return int(static(d, a[1]).(float64)) - 1
		}
		if op == "sma" || op == "rma" || op == "rsi" {
			extra := int(static(d, a[2]).(float64)) - 1
			if op == "rsi" {
				extra++
			}
			return plus(calc(a[1]), extra)
		}
		w := 0
		end := len(a)
		if op == "ema" || op == "highest" || op == "lowest" {
			end = 2
		}
		for _, child := range a[1:end] {
			w = max(w, calc(child))
		}
		return w
	}
	w := 0
	for _, s := range d.Series {
		w = max(w, calc(s.Name))
	}
	for _, s := range []*Side{d.Long, d.Short} {
		if s != nil {
			w = max(w, calc(s.Entry), calc(s.Exit))
		}
	}
	return w
}
