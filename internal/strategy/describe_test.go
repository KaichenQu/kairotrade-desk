package strategy

import (
	"strings"
	"testing"
)

func TestDescribeFoldsConstantConditions(t *testing.T) {
	for _, d := range []Definition{CoreV2(), fusionDefinition(t)} {
		for _, flag := range []bool{true, false} {
			d.Params["requireTurn"] = flag
			for _, rule := range Describe(d) {
				if strings.Contains(rule.Expression, "IF(true") || strings.Contains(rule.Expression, "IF(false") {
					t.Fatal(d.Name, flag, rule)
				}
			}
		}
	}
	d := CoreV2()
	d.Series = append(d.Series, Series{Name: "constantChoice", Type: "number", Expr: expr("if", true, expr("if", false, float64(2), float64(3)), float64(4))})
	found := false
	for _, rule := range Describe(d) {
		if rule.Name == "constantChoice" {
			found = true
			if rule.Expression != "3" {
				t.Fatal(rule)
			}
		}
	}
	if !found {
		t.Fatal("constant rule absent")
	}
}
