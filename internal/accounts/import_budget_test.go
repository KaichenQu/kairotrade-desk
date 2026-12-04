package accounts

import (
	"kairotrade/internal/core"
	"testing"
)

func TestImportBudgetRequiresModelBoundAndPreservesConfiguredTokenPrices(t *testing.T) {
	s := &Service{app: &core.App{Env: map[string]string{}}}
	if _, err := s.planImport(1); err == nil {
		t.Fatal("unknown prompt ceiling authorized a model")
	}
	s.app.Env["NOTE_IMPORT_PROMPT_BOUND_MODEL"] = "deepseek-flash"
	s.app.Env["NOTE_IMPORT_MAX_PROMPT_TOKENS"] = "1048576"
	budget, err := s.planImport(4)
	if err != nil {
		t.Fatal(err)
	}
	if budget.outputLimit != 8192 || budget.maximum < 4 {
		t.Fatal("unbounded or incomplete batch")
	}
	// Use a separate wider output limit only for checking the existing pricing
	// formula against the established million-token input/output example.
	formula := *budget
	formula.outputLimit = 1_000_000
	if fee, err := formula.charge(1_000_000, 1_000_000); err != nil || fee != 42 {
		t.Fatal(fee, err)
	}
	if fee, err := budget.charge(0, 0); err != nil || fee != 1 {
		t.Fatal(fee, err)
	}
	if _, err := budget.charge(budget.promptLimit+1, 1); err == nil {
		t.Fatal("prompt overflow accepted")
	}
	if _, err := budget.charge(1, 8193); err == nil {
		t.Fatal("completion overflow accepted")
	}
	if _, err := s.planImport(5); err == nil {
		t.Fatal("unbounded batch accepted")
	}
	for _, value := range []string{"", "-1", "1.2", "99999999"} {
		s.app.Env["NOTE_IMPORT_MAX_PROMPT_TOKENS"] = value
		if _, err := s.planImport(1); err == nil {
			t.Fatal("invalid prompt bound", value)
		}
	}
	s.app.Env["NOTE_IMPORT_MAX_PROMPT_TOKENS"] = "1048576"
	for _, value := range []string{"NaN", "-0.1", "Infinity", "1000000000000000000000000"} {
		s.app.Env["DEEPSEEK_INPUT_USD_PER_MTOK"] = value
		if _, err := s.planImport(1); err == nil {
			t.Fatal("invalid rate", value)
		}
	}
}
