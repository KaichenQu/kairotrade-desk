package importer

import "context"

type scanWork struct {
	ctx   context.Context
	steps uint64 // wide enough that a quadratic count on 64 KiB input cannot wrap
}

type scanStopped struct{ cause error }

func (w *scanWork) check() {
	if w == nil {
		return
	}
	w.steps++
	if w.steps&255 == 0 {
		w.poll()
	}
}

func (w *scanWork) poll() {
	if err := w.ctx.Err(); err != nil {
		panic(scanStopped{err})
	}
}

// Only cancellation unwinds the recursive scanner; unrelated panics propagate.
func scan(ctx context.Context, script string) (result scanResult, err error) {
	defer func() {
		if stopped := recover(); stopped != nil {
			if stop, ok := stopped.(scanStopped); ok {
				result, err = scanResult{}, stop.cause
				return
			}
			panic(stopped)
		}
	}()
	if err = ctx.Err(); err != nil {
		return
	}
	var work *scanWork
	if ctx.Done() != nil {
		work = &scanWork{ctx: ctx}
	}
	result = scanText(script, work)
	if err = ctx.Err(); err != nil {
		result = scanResult{}
	}
	return
}

func (s statement) work() *scanWork {
	if len(s) != 0 && s[0].syntax != nil {
		return s[0].syntax.work
	}
	return nil
}

func statementWork(ss []statement) *scanWork {
	if len(ss) != 0 {
		return ss[0].work()
	}
	return nil
}

type statementSyntax struct {
	work      *scanWork
	pairs     []int
	arguments map[int][]statement
	options   []bool
	exitArgs  []bool
	literals  []int
}

func indexStatement(s statement, work *scanWork) {
	x := &statementSyntax{work: work, pairs: make([]int, len(s)), arguments: map[int][]statement{}, options: make([]bool, len(s)), exitArgs: make([]bool, len(s)), literals: make([]int, len(s)+1)}
	type frame struct {
		open, start int
		args        []statement
	}
	stack := []frame{}
	for i := range s {
		work.check()
		s[i].syntax, s[i].offset = x, i
		x.pairs[i] = -1
		x.literals[i+1] = x.literals[i]
		if s[i].literal {
			x.literals[i+1]++
		}
		switch s[i].text {
		case "(", "[":
			start := -1
			if s[i].text == "[" || i > 0 && identifier(s[i-1].text) {
				start = i + 1
			}
			stack = append(stack, frame{open: i, start: start})
		case ",":
			if len(stack) != 0 {
				f := &stack[len(stack)-1]
				if f.start >= 0 {
					f.args = append(f.args, s[f.start:i])
					f.start = i + 1
				}
			}
		case ")", "]":
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if f.start >= 0 {
				if f.start < i {
					f.args = append(f.args, s[f.start:i])
				}
				x.arguments[f.open] = f.args
			}
			x.pairs[f.open], x.pairs[i] = i, f.open
		}
	}
	deltas := make([]int, len(s)+1)
	for i, t := range s {
		work.check()
		if i+1 >= len(s) || s[i+1].text != "(" {
			continue
		}
		if t.text == "strategy.exit" {
			deltas[i+2]++
			deltas[x.pairs[i+1]]--
		}
		if t.text != "input.string" && t.text != "input.int" && t.text != "input.float" {
			continue
		}
		options := inputOptionValues(x.arguments[i+1])
		if len(options) < 2 || options[0].text != "[" || options[len(options)-1].text != "]" {
			continue
		}
		valid := true
		for _, option := range arguments(options[1 : len(options)-1]) {
			work.check()
			if t.text == "input.string" {
				valid = len(option) == 1 && option[0].literal
			} else {
				_, valid = numeric(option)
			}
			if !valid {
				break
			}
		}
		x.options[options[0].offset] = valid
	}
	depth := 0
	for i := range s {
		work.check()
		depth += deltas[i]
		x.exitArgs[i] = depth > 0
	}
}
