package accounts

import (
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"kairotrade/internal/llm"
)

var importPriceDecimal = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)$`)

type importBudget struct {
	promptLimit int
	outputLimit int
	maximum     int
	inputRate   *big.Rat
	outputRate  *big.Rat
}

func (s *Service) planImport(chunks int) (*importBudget, error) {
	if chunks < 1 || chunks > 4 {
		return nil, errors.New("invalid import batch")
	}
	model := llm.New(s.app).Model()
	// This is a verified whole-model prompt ceiling, not a characters/4
	// estimate. Unknown model/context bounds cannot authorize a paid request.
	if model != "deepseek-flash" || s.app.Get("NOTE_IMPORT_PROMPT_BOUND_MODEL", "") != model {
		return nil, errors.New("import token ceiling is not configured for this model")
	}
	prompt, err := strconv.Atoi(s.app.Get("NOTE_IMPORT_MAX_PROMPT_TOKENS", ""))
	if err != nil || prompt < 1_048_576 || prompt > 2_097_152 {
		return nil, errors.New("invalid import prompt ceiling")
	}
	in := strings.TrimSpace(s.app.Get("DEEPSEEK_INPUT_USD_PER_MTOK", ".07"))
	out := strings.TrimSpace(s.app.Get("DEEPSEEK_OUTPUT_USD_PER_MTOK", ".28"))
	if len(in) > 32 || len(out) > 32 || !importPriceDecimal.MatchString(in) || !importPriceDecimal.MatchString(out) {
		return nil, errors.New("import rates require bounded nonnegative decimal values")
	}
	input, ok := new(big.Rat).SetString(in)
	output, yes := new(big.Rat).SetString(out)
	if !ok || !yes || input.Sign() < 0 || output.Sign() < 0 ||
		input.Cmp(big.NewRat(1_000_000, 1)) > 0 || output.Cmp(big.NewRat(1_000_000, 1)) > 0 {
		return nil, errors.New("invalid import pricing configuration")
	}
	budget := &importBudget{promptLimit: prompt, outputLimit: 8192, inputRate: input, outputRate: output}
	perCall, err := budget.charge(prompt, budget.outputLimit)
	if err != nil || perCall > 1_000_000/chunks {
		return nil, errors.New("import budget exceeds the supported maximum")
	}
	budget.maximum = perCall * chunks
	return budget, nil
}

func (b *importBudget) charge(prompt, completion int) (int, error) {
	if prompt < 0 || prompt > b.promptLimit || completion < 0 || completion > b.outputLimit {
		return 0, errors.New("reported usage exceeds the prepaid bound")
	}
	input := new(big.Rat).Mul(big.NewRat(int64(prompt), 1), b.inputRate)
	output := new(big.Rat).Mul(big.NewRat(int64(completion), 1), b.outputRate)
	// Preserve configured dollars/million, 20% markup, 100 pips/dollar, and
	// per-chunk ceil/minimum-one pricing. Use exact arithmetic, not floats.
	fee := new(big.Rat).Mul(new(big.Rat).Add(input, output), big.NewRat(120, 1_000_000))
	fee.Sub(fee, big.NewRat(1, 1_000_000_000))
	ceil := new(big.Int).Add(fee.Num(), new(big.Int).Sub(fee.Denom(), big.NewInt(1)))
	ceil.Quo(ceil, fee.Denom())
	if !ceil.IsInt64() || ceil.Int64() > 1_000_000 {
		return 0, errors.New("invalid import cost")
	}
	return max(1, int(ceil.Int64())), nil
}
