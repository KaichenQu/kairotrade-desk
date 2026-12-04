package ai

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"kairotrade/internal/core"
)

var researchSymbol = regexpSymbol()

func regexpSymbol() *regexp.Regexp {
	return regexp.MustCompile(`^(?:[A-Z][A-Z0-9_]{0,15}:)?[A-Z0-9^][A-Z0-9.!^=-]{0,23}$`)
}

type ResearchInput struct {
	Question, Symbol, Provider, Lang, ChartContext string
	// Watchlist is the user's saved symbols; the market block reads them when no symbol is given.
	Watchlist []string
}

func ValidateResearch(body M) (ResearchInput, error) {
	return validateResearch(body, core.LanguageForTag(core.String(body["lang"])))
}

func validateResearch(body M, lang core.Language) (ResearchInput, error) {
	if raw, present := body["lang"]; present {
		value, valid := raw.(string)
		if !valid || !core.ValidLanguage(value) {
			return ResearchInput{}, core.Copy("请选择有效的回答语言。", "Choose a supported language.")
		}
	}
	q, ok := body["question"].(string)
	if !ok || strings.TrimSpace(q) == "" || len(utf16.Encode([]rune(q))) > 2000 {
		return ResearchInput{}, core.Copy("研究问题不能为空，且不超过 2000 个字符。", "Enter a research question of up to 2,000 characters.")
	}
	// Legacy agent and customFocus fields do not select a prompt or evidence path.
	provider, providerErr := modelConnection(body)
	if providerErr != nil || (body["provider"] != nil && provider == "") {
		return ResearchInput{}, core.Copy("请选择有效的研究模型。", "Choose a supported research model.")
	}
	if provider == "" {
		provider = "server"
	}

	symbol := ""
	if raw, present := body["symbol"]; present {
		var yes bool
		symbol, yes = raw.(string)
		if !yes {
			return ResearchInput{}, core.Copy("股票代码需要是字符串，例如 AAPL 或 NASDAQ:AAPL。", "Enter a ticker such as AAPL or NASDAQ:AAPL.")
		}
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol != "" && !researchSymbol.MatchString(symbol) {
		return ResearchInput{}, core.Copy("股票代码格式不正确，例如 AAPL、NASDAQ:AAPL 或 SSE:600519。", "Enter a valid ticker such as AAPL, NASDAQ:AAPL, or SSE:600519.")
	}
	watchlist := []string{}
	if raw, present := body["watchlist"]; present {
		items, valid := raw.([]any)
		if !valid || len(items) > 12 {
			return ResearchInput{}, core.Copy("自选代码最多 12 个，例如 AAPL 或 NASDAQ:AAPL。", "Enter up to 12 watchlist tickers, such as AAPL or NASDAQ:AAPL.")
		}
		for _, item := range items {
			text, valid := item.(string)
			text = strings.ToUpper(strings.TrimSpace(text))
			if !valid || !researchSymbol.MatchString(text) {
				return ResearchInput{}, core.Copy("自选代码格式不正确，例如 AAPL、NASDAQ:AAPL 或 SSE:600519。", "Enter valid watchlist tickers such as AAPL, NASDAQ:AAPL, or SSE:600519.")
			}
			if !slices.Contains(watchlist, text) {
				watchlist = append(watchlist, text)
			}
		}
	}
	chart, err := parseChartContext(body, lang)
	if err != nil {
		return ResearchInput{}, err
	}
	return ResearchInput{ChartContext: chart, Question: strings.TrimSpace(q), Symbol: symbol, Provider: provider, Lang: string(lang), Watchlist: watchlist}, nil
}
