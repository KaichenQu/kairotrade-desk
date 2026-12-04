package importer

type symbol struct {
	statement int
	name      string
}

func resolve(view scopeView, name string) (symbol, bool) {
	b, ok := view.lookup(name)
	return symbol{b.statement, name}, ok
}

// offset maps RHS slices back to the statement's cached token roles.
func containsTaint(s statement, view scopeView, tainted map[symbol]bool, offset int) bool {
	work := s.work()
	for i, t := range s {
		work.check()
		if view.binders[offset+i] || view.labels[offset+i] {
			continue
		}
		if id, ok := resolve(readScope(view, offset+i, view.signatureEnd), t.text); ok && tainted[id] {
			return true
		}
	}
	return false
}

type riskScan struct {
	locked       map[symbol]bool
	lastWrites   map[symbol]int
	tainted      map[symbol]bool
	declarations map[int]bool
	numeric      map[symbol]float64
	constants    map[symbol]bool
	sides        map[string]string
	presentation map[int]bool
	values       map[symbol]riskTerm
	aliases      map[symbol]bool
	entries      map[int]lockAssignment
	bools        map[symbol]bool
	parents      []int
	negations    [][]bool
}

func booleanInputs(ss []statement) map[symbol]bool {
	work := statementWork(ss)
	result := map[symbol]bool{}
	for i, s := range ss {
		work.check()
		d, ok := statementDeclaration(s)
		if !ok || len(d.rhs) < 3 {
			continue
		}
		name := d.rhs[0].text
		if name != "input.bool" && name != "input" || d.rhs[1].text != "(" || callEnd(d.rhs, 1) != len(d.rhs)-1 {
			continue
		}
		args := arguments(d.rhs[2:callEnd(d.rhs, 1)])
		if len(args) == 0 {
			continue
		}
		def := args[0]
		for _, arg := range args {
			work.check()
			if len(arg) > 2 && texts(arg[:2]) == "defval =" {
				def = arg[2:]
			}
		}
		if len(def) == 1 && (def[0].text == "true" || def[0].text == "false") {
			result[symbol{i, d.name}] = true
		}
	}
	return result
}

func positionGuard(s statement, i int) bool {
	if i+2 >= len(s) || s[i].text != "strategy.position_size" {
		return false
	}
	if zero, ok := numeric(s[i+2 : i+3]); !ok || zero != 0 {
		return false
	}
	switch s[i+1].text {
	case ">", "<", "!=":
	default:
		return false
	}
	if i > 0 {
		switch s[i-1].text {
		case "if", "and", "or", "not", "(", "=", ",":
		default:
			return false
		}
	}
	if i+3 < len(s) {
		switch s[i+3].text {
		case "and", "or", ")", ",", "?", ":":
		default:
			return false
		}
	}
	return true
}

// Risk gates are static boolean inputs, missing-lock checks and position guards;
// price/indicator conditions cannot enable or disable brackets bar by bar.
func riskHeader(s statement, view scopeView, tainted, bools map[symbol]bool) bool {
	work := s.work()
	if len(s) < 2 || s[0].text != "if" {
		return false
	}
	pos := 1
	var term func() bool
	var expression func() bool
	term = func() bool {
		work.check()
		if pos >= len(s) {
			return false
		}
		if s[pos].text == "not" {
			pos++
			return term()
		}
		if s[pos].text == "(" {
			pos++
			if !expression() || pos >= len(s) || s[pos].text != ")" {
				return false
			}
			pos++
			return true
		}
		if pos+3 < len(s) && texts(s[pos:pos+2]) == "na (" && s[pos+3].text == ")" {
			id, ok := resolve(view, s[pos+2].text)
			if !ok || !tainted[id] {
				return false
			}
			pos += 4
			return true
		}
		if s[pos].text == "strategy.position_size" {
			if !positionGuard(s, pos) {
				return false
			}
			pos += 3
			return true
		}
		id, ok := resolve(view, s[pos].text)
		if ok && bools[id] || s[pos].text == "true" || s[pos].text == "false" {
			pos++
			return true
		}
		return false
	}
	expression = func() bool {
		work.check()
		if !term() {
			return false
		}
		for pos < len(s) && s[pos].text == "and" {
			work.check()
			pos++
			if !term() {
				return false
			}
		}
		return true
	}
	return expression() && pos == len(s)
}

func riskBlock(ss []statement, i int, views []scopeView, tainted, bools map[symbol]bool, numeric map[symbol]float64, presentation map[int]bool, aliases map[symbol]bool) bool {
	work := statementWork(ss)
	if !riskHeader(riskCondition(ss, i), views[i], tainted, bools) {
		return false
	}
	exit := false
	for j := i + 1; j < blockEnd(ss, i); j++ {
		work.check()
		if presentation[j] {
			continue
		}
		s := ss[j]
		if s[0].text == "strategy.exit" {
			exit = true
			continue
		}
		if d, ok := statementDeclaration(s); ok {
			if aliases[symbol{j, d.name}] {
				continue
			}
			if _, constant := numeric[symbol{j, d.name}]; constant {
				continue
			}
			if tainted[symbol{j, d.name}] && riskArithmetic(d.rhs, views[j], tainted, numeric, aliases) {
				continue
			}
		}
		if riskHeader(riskCondition(ss, j), views[j], tainted, bools) {
			continue
		}
		return false
	}
	return exit
}

func analyzeRisk(ss []statement, views []scopeView, presentation map[int]bool) riskScan {
	work := statementWork(ss)
	numbers, constants, values := numericBindings(ss, views)
	result := riskScan{locked: map[symbol]bool{}, lastWrites: map[symbol]int{}, tainted: map[symbol]bool{}, declarations: map[int]bool{}, numeric: numbers, constants: constants, sides: entryDirections(ss, presentation), presentation: presentation, values: values, aliases: anchorAliases(ss, views), entries: map[int]lockAssignment{}}
	atrs := map[symbol]bool{}
	bools := booleanInputs(ss)
	result.bools = bools
	stack := []int{}
	for i, s := range ss {
		work.check()
		for len(stack) > 0 && ss[stack[len(stack)-1]][0].column >= s[0].column {
			work.check()
			stack = stack[:len(stack)-1]
		}
		parent := -1
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		result.parents = append(result.parents, parent)
		result.negations = append(result.negations, tokenNegations(s))
		stack = append(stack, i)
	}
	for i, s := range ss {
		work.check()
		if d, ok := statementDeclaration(s); ok && result.parents[i] == -1 && len(d.rhs) > 1 && texts(d.rhs[:2]) == "ta.atr (" && callEnd(d.rhs, 1) == len(d.rhs)-1 {
			atrs[symbol{i, d.name}] = true
		}
	}
	assignments := map[symbol][][2]int{}
	for j, st := range ss {
		work.check()
		for k, t := range st {
			work.check()
			if k+1 >= len(st) || st[k+1].text != ":=" {
				continue
			}
			if id, ok := resolve(views[j], t.text); ok {
				assignments[id] = append(assignments[id], [2]int{j, k})
			}
		}
	}
	for declaration, s := range ss {
		work.check()
		if len(s) != 5 || texts(s[:2]) != "var float" || texts(s[3:]) != "= na" {
			continue
		}
		lock := symbol{declaration, s[2].text}
		writes := 0
		lastWrite := 0
		entryWrites := map[int]lockAssignment{}
		valid := true
		for _, site := range assignments[lock] {
			work.check()
			j, k := site[0], site[1]
			st := ss[j]
			if k != 0 || len(st) != 3 || j == 0 || j+1 >= len(ss) {
				valid = false
				continue
			}
			atr, found := resolve(views[j], st[2].text)
			parent, next := ss[j-1], ss[j+1]
			if !found || !atrs[atr] || len(parent) < 2 || parent[0].text != "if" || parent[0].column >= st[0].column || next[0].column != st[0].column || next[0].text != "strategy.entry" || blockEnd(ss, j-1) != j+2 {
				valid = false
				continue
			}
			writes++
			lastWrite = st[0].line
			entryWrites[j+1] = lockAssignment{lock: lock, atr: atr}
		}
		if !valid || writes == 0 {
			continue
		}
		tainted := map[symbol]bool{lock: true}
		for j, st := range ss {
			work.check()
			if j == declaration || presentation[j] {
				continue
			}
			if d, ok := statementDeclaration(st); ok && containsTaint(d.rhs, views[j], tainted, d.index+2) {
				if !riskArithmetic(d.rhs, views[j], tainted, result.numeric, result.aliases) {
					valid = false
					break
				}
				tainted[symbol{j, d.name}] = true
			}
		}
		if !valid {
			continue
		}
		for j, st := range ss {
			work.check()
			if j == declaration || presentation[j] {
				continue
			}
			// Reassignment's target is a write, not a read.
			read, offset := st, 0
			if len(st) > 1 && st[1].text == ":=" {
				read, offset = st[2:], 2
			}
			if !containsTaint(read, views[j], tainted, offset) {
				continue
			}
			if d, ok := statementDeclaration(st); ok && tainted[symbol{j, d.name}] {
				continue
			}
			if st[0].text == "strategy.exit" {
				continue
			}
			if st[0].text == "if" && riskBlock(ss, j, views, tainted, bools, result.numeric, presentation, result.aliases) {
				continue
			}
			valid = false
			break
		}
		if !valid {
			continue
		}
		result.locked[lock] = true
		result.lastWrites[lock] = lastWrite
		for entry, assignment := range entryWrites {
			work.check()
			result.entries[entry] = assignment
		}
		for id := range tainted {
			work.check()
			result.tainted[id] = true
		}
	}
	return result
}

func insideExitArguments(s statement, index int) bool {
	return s[0].syntax.exitArgs[s[index].offset]
}

func numericBindings(ss []statement, views []scopeView) (map[symbol]float64, map[symbol]bool, map[symbol]riskTerm) {
	work := statementWork(ss)
	values, fixed, symbolic := map[symbol]float64{}, map[symbol]bool{}, map[symbol]riskTerm{}
	constants := bracketParser{risk: riskScan{numeric: values, constants: fixed, values: symbolic}}
	for i, s := range ss {
		work.check()
		d, ok := statementDeclaration(s)
		if !ok {
			continue
		}
		if value := constants.parse(d.rhs, views[i]); value.valid && !value.average && value.locks == 0 {
			values[symbol{i, d.name}] = value.factor
			fixed[symbol{i, d.name}] = value.fixed
			symbolic[symbol{i, d.name}] = value
			continue
		}
		if len(d.rhs) < 3 || d.rhs[1].text != "(" || callEnd(d.rhs, 1) != len(d.rhs)-1 {
			continue
		}
		switch d.rhs[0].text {
		case "input", "input.int", "input.float":
		default:
			continue
		}
		args := arguments(d.rhs[2 : len(d.rhs)-1])
		if len(args) > 0 {
			if value, ok := numeric(callArgument(args, "defval", 0)); ok {
				values[symbol{i, d.name}] = value
				symbolic[symbol{i, d.name}] = riskTerm{valid: true, factor: value, coefficient: 1, params: map[symbol]int{{i, d.name}: 1}}
			}
		}
	}
	return values, fixed, symbolic
}

func riskArithmetic(rhs statement, view scopeView, tainted map[symbol]bool, inputs map[symbol]float64, aliases map[symbol]bool) bool {
	work := rhs.work()
	for i, t := range rhs {
		work.check()
		if t.literal || i+1 < len(rhs) && rhs[i+1].text == "(" && identifier(t.text) {
			return false
		}
		if identifier(t.text) && t.text != "strategy.position_avg_price" {
			id, ok := resolve(view, t.text)
			_, input := inputs[id]
			if !ok || !tainted[id] && !input && !aliases[id] {
				return false
			}
		} else if !identifier(t.text) && t.text != "+" && t.text != "-" && t.text != "*" && t.text != "/" && t.text != "(" && t.text != ")" {
			if _, ok := numeric(statement{t}); !ok {
				return false
			}
		}
	}
	return true
}
