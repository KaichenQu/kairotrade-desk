package importer

import (
	"sort"
	"strings"
)

type binding struct {
	statement int
	helper    bool
}
type lexicalScope struct {
	parent *lexicalScope
	names  map[string][]binding
}
type scopeView struct {
	scope           *lexicalScope
	position        int
	parameters      map[string]binding
	labels, binders []bool
	signatureEnd    int
	work            *scanWork
}

func (v scopeView) lookup(name string) (binding, bool) {
	if b, ok := v.parameters[name]; ok {
		return b, true
	}
	for scope := v.scope; scope != nil; scope = scope.parent {
		v.work.check()
		records := scope.names[name]
		i := sort.Search(len(records), func(i int) bool {
			v.work.check()
			return records[i].statement >= v.position
		})
		if i > 0 {
			return records[i-1], true
		}
	}
	return binding{}, false
}
func (v scopeView) helper(name string) bool { b, ok := v.lookup(name); return ok && b.helper }

type declarationInfo struct {
	name  string
	index int
	rhs   statement
}

func statementDeclaration(s statement) (declarationInfo, bool) {
	if len(s) == 0 || s[0].text == "if" || s[0].text == "for" {
		return declarationInfo{}, false
	}
	start := 0
	if s[0].text == "var" || s[0].text == "varip" {
		start = 1
	}
	if start+2 < len(s) && s[start+1].text == "=" {
		return declarationInfo{s[start].text, start, s[start+2:]}, true
	}
	if start+3 < len(s) && s[start+2].text == "=" {
		switch s[start].text {
		case "float", "int", "bool", "string", "table", "line", "label", "box":
			return declarationInfo{s[start+1].text, start + 1, s[start+3:]}, true
		}
	}
	return declarationInfo{}, false
}
func plainIdentifier(name string) bool { return identifier(name) && !strings.Contains(name, ".") }
func helperParameters(s statement) map[string]binding {
	work := s.work()
	names := map[string]binding{}
	for _, arg := range arguments(s[2:callEnd(s, 1)]) {
		work.check()
		end := len(arg)
		for i, t := range arg {
			work.check()
			if t.text == "=" {
				end = i
				break
			}
		}
		if end > 0 && plainIdentifier(arg[end-1].text) {
			names[arg[end-1].text] = binding{}
		}
	}
	return names
}

// Snapshots describe each statement before its declaration takes effect. Child
// frames own loop variables and function parameters, including exempt drawings.
func scopes(ss []statement) ([]scopeView, map[string]bool) {
	work := statementWork(ss)
	type frame struct {
		column int
		scope  *lexicalScope
	}
	root := &lexicalScope{names: map[string][]binding{}}
	stack := []frame{{0, root}}
	views := make([]scopeView, len(ss))
	all := map[string]bool{}
	pending := map[string]binding{}
	for i, s := range ss {
		work.check()
		column := s[0].column
		for len(stack) > 1 && stack[len(stack)-1].column > column {
			work.check()
			stack = stack[:len(stack)-1]
		}
		if column > stack[len(stack)-1].column {
			child := &lexicalScope{parent: stack[len(stack)-1].scope, names: map[string][]binding{}}
			for name, b := range pending {
				work.check()
				child.names[name] = []binding{b}
			}
			stack = append(stack, frame{column, child})
		}
		current := stack[len(stack)-1].scope
		pending = map[string]binding{}
		own := map[string]binding{}
		if helperDeclaration(s) {
			for name := range helperParameters(s) {
				work.check()
				b := binding{i, false}
				own[name] = b
				pending[name] = b
				all[name] = true
			}
		}
		labels, binders, signatureEnd := scopeTokens(s)
		views[i] = scopeView{scope: current, position: i, parameters: own, labels: labels, binders: binders, signatureEnd: signatureEnd, work: s.work()}
		if helperDeclaration(s) {
			name := s[0].text
			current.names[name] = append(current.names[name], binding{i, true})
			all[name] = true
		} else if d, ok := statementDeclaration(s); ok && plainIdentifier(d.name) {
			current.names[d.name] = append(current.names[d.name], binding{i, false})
			all[d.name] = true
		} else if len(s) > 1 && s[0].text == "for" && plainIdentifier(s[1].text) {
			pending[s[1].text] = binding{i, false}
			all[s[1].text] = true
		}
	}
	return views, all
}

func scopeTokens(s statement) (labels, binders []bool, signatureEnd int) {
	work := s.work()
	labels, binders = make([]bool, len(s)), make([]bool, len(s))
	signatureEnd = helperSignatureEnd(s)
	if signatureEnd >= 0 {
		binders[0] = true
	} else if d, ok := statementDeclaration(s); ok && plainIdentifier(d.name) {
		binders[d.index] = true
	} else if len(s) > 1 && s[0].text == "for" && plainIdentifier(s[1].text) {
		binders[1] = true
	}
	calls := []bool{}
	parameterStart, parameterDepth, parameterBound := 2, 0, false
	for i, t := range s {
		work.check()
		labels[i] = i+1 < len(s) && s[i+1].text == "=" && len(calls) > 0 && calls[len(calls)-1]
		if i >= 2 && i <= signatureEnd {
			boundary := t.text == "=" || parameterDepth == 0 && (t.text == "," || i == signatureEnd)
			if boundary && !parameterBound {
				if i > parameterStart && plainIdentifier(s[i-1].text) {
					binders[i-1] = true
				}
				parameterBound = true
			}
			if t.text == "," && parameterDepth == 0 {
				parameterStart, parameterBound = i+1, false
			}
			if t.text == "(" || t.text == "[" {
				parameterDepth++
			}
			if t.text == ")" || t.text == "]" {
				parameterDepth--
			}
		}
		if t.text == "(" {
			call := i > 0 && identifier(s[i-1].text)
			if call {
				switch s[i-1].text {
				case "if", "and", "or", "not", "switch", "for", "while":
					call = false
				}
			}
			calls = append(calls, call)
		}
		if t.text == ")" && len(calls) > 0 {
			calls = calls[:len(calls)-1]
		}
	}
	return labels, binders, signatureEnd
}

func helperSignatureEnd(s statement) int {
	if helperDeclaration(s) {
		return callEnd(s, 1)
	}
	return -1
}

func readScope(view scopeView, index, signatureEnd int) scopeView {
	if index <= signatureEnd {
		view.parameters = nil
	}
	return view
}
