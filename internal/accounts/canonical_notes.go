package accounts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"kairotrade/internal/core"
)

var parens = regexp.MustCompile(`\(.*?\)`)
var nonSymbol = regexp.MustCompile(`[^A-Z0-9]`)
var suffix = regexp.MustCompile(`(USDT|USDC|PERP|USD)$`)
var dateRE = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})`)
var compactDate = regexp.MustCompile(`^(\d{2}|\d{4})(\d{2})(\d{2})$`)
var idRE = regexp.MustCompile(`(?i)^[0-9a-f-]{36}$`)
var numericSpace = regexp.MustCompile(`[,\s]`)
var filenameDate = regexp.MustCompile(`\d{6,8}`)
var sourceSet = map[string]bool{"obsidian_sync": true, "web_form": true, "md_upload": true, "csv": true, "freetext": true}
var frontKeys = []string{"symbol", "symbol_raw", "date", "direction", "entry_price", "stop_loss", "take_profit", "risk_reward", "outcome", "confidence", "analysis_type", "source"}

func str(v any) string {
	if v == nil {
		return ""
	}
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		if err == nil {
			return numberString(f)
		}
	case float64:
		return numberString(n)
	case float32:
		return numberString(float64(n))
	}
	return fmt.Sprint(v)
}
func numberString(n float64) string {
	if n == 0 {
		return "0"
	}
	a := math.Abs(n)
	if a >= 1e-6 && a < 1e21 {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	text := strconv.FormatFloat(n, 'e', -1, 64)
	parts := strings.SplitN(text, "e", 2)
	if len(parts) == 2 {
		exponent, err := strconv.Atoi(parts[1])
		if err == nil {
			sign := ""
			if exponent >= 0 {
				sign = "+"
			}
			return parts[0] + "e" + sign + strconv.Itoa(exponent)
		}
	}
	return text
}

func normalizeSymbol(v any) string {
	s := nonSymbol.ReplaceAllString(parens.ReplaceAllString(strings.ToUpper(strings.TrimSpace(str(v))), ""), "")
	s = suffix.ReplaceAllString(s, "")
	return strings.TrimSuffix(s, "1")
}
func normDate(v any) string {
	s := strings.TrimSpace(str(v))
	if m := dateRE.FindStringSubmatch(s); m != nil {
		return m[1] + "-" + m[2] + "-" + m[3]
	}
	if m := compactDate.FindStringSubmatch(s); m != nil {
		y := m[1]
		if len(y) == 2 {
			y = "20" + y
		}
		return y + "-" + m[2] + "-" + m[3]
	}
	return ""
}
func containsAny(s string, terms ...string) bool {
	for _, term := range terms {
		if strings.Contains(s, term) {
			return true
		}
	}
	return false
}
func direction(v any) string {
	const longToken, shortToken = "多", "空"
	s := strings.ToLower(str(v))
	if containsAny(s, longToken, "long", "buy") {
		return "long"
	}
	if containsAny(s, shortToken, "short", "sell") {
		return "short"
	}
	return "neutral"
}
func outcome(v any) string {
	const (
		winToken, takeProfitToken = "盈", "止盈"
		lossToken, stopLossToken  = "亏", "止损"
		breakEvenToken            = "保本"
		holdingToken, activeToken = "持仓", "进行"
	)
	s := strings.ToLower(str(v))
	if containsAny(s, "win", winToken, "profit", takeProfitToken, "tp") {
		return "win"
	}
	if containsAny(s, "loss", lossToken, stopLossToken, "sl") {
		return "loss"
	}
	if containsAny(s, "break", breakEvenToken) || regexp.MustCompile(`\bbe\b`).MatchString(s) {
		return "breakeven"
	}
	if containsAny(s, "open", holdingToken, "holding", activeToken) {
		return "open"
	}
	return "unknown"
}
func normNumber(v any) any {
	if v == nil || str(v) == "" {
		return nil
	}
	s := numericSpace.ReplaceAllString(str(v), "")
	if s == "" {
		return float64(0)
	}
	n, e := strconv.ParseFloat(s, 64)
	if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return n
}
func validateNote(c map[string]any) (map[string]any, error) {
	raw := strings.TrimSpace(str(c["symbol_raw"]))
	if raw == "" {
		raw = strings.TrimSpace(str(c["symbol"]))
	}
	sym := normalizeSymbol(raw)
	date := normDate(c["date"])
	var errs []core.Bilingual
	if sym == "" {
		errs = append(errs, core.Copy("请输入有效的标的代码。", "Enter a valid ticker."))
	}
	if date == "" {
		errs = append(errs, core.Copy("请输入有效的交易日期。", "Enter a valid trade date."))
	}
	source := str(c["source"])
	if !sourceSet[source] {
		errs = append(errs, core.Copy("请选择有效的笔记来源。", "Choose a valid note source."))
	}
	if len(errs) > 0 {
		zh, en := make([]string, 0, len(errs)), make([]string, 0, len(errs))
		for _, message := range errs {
			zh, en = append(zh, message.Text(core.Chinese)), append(en, message.Text(core.English))
		}
		return nil, core.Copy(strings.Join(zh, " "), strings.Join(en, "; "))
	}
	analysis := strings.TrimSpace(str(c["analysis_type"]))
	if analysis == "" {
		analysis = "unknown"
	}
	confidence := normNumber(c["confidence"])
	if confidence != nil {
		n := math.Floor(core.Number(confidence) + .5)
		if n < 1 || n > 5 {
			confidence = nil
		} else {
			confidence = n
		}
	}
	return map[string]any{"symbol": sym, "symbol_raw": raw, "date": date, "direction": direction(c["direction"]), "entry_price": normNumber(c["entry_price"]), "stop_loss": normNumber(c["stop_loss"]), "take_profit": normNumber(c["take_profit"]), "risk_reward": normNumber(c["risk_reward"]), "outcome": outcome(c["outcome"]), "confidence": confidence, "analysis_type": analysis, "source": source}, nil
}
func canonicalMD(fields map[string]any, body string) string {
	lines := []string{"---", "schema_version: 1"}
	for _, k := range frontKeys {
		v := fields[k]
		if v != nil && str(v) != "" {
			lines = append(lines, k+": "+str(v))
		}
	}
	lines = append(lines, "---", "")
	if body = strings.TrimSpace(body); body != "" {
		lines = append(lines, body, "")
	}
	return strings.Join(lines, "\n")
}
func parseMD(text string) (map[string]any, string, bool) {
	if !strings.HasPrefix(text, "---\n") {
		return nil, "", false
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return nil, "", false
	}
	end += 4
	tail := text[end+4:]
	if tail != "" && !strings.HasPrefix(tail, "\n") {
		return nil, "", false
	}
	fm := map[string]any{}
	for _, line := range strings.Split(text[4:end], "\n") {
		if len(line) == 0 || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		kv := strings.SplitN(line, ":", 2)
		if len(kv) == 2 {
			fm[strings.TrimSpace(kv[0])] = strings.TrimSpace(kv[1])
		}
	}
	return fm, strings.TrimSpace(tail), true
}
func mapFrontmatter(fm map[string]any, date string) map[string]any {
	const (
		tickerField     = "品种/ticker"
		directionField  = "方向/direction"
		entryField      = "入场/entry_price"
		stopField       = "止损/stop_loss"
		targetField     = "目标位/take_profit"
		riskRewardField = "盈亏比/risk_reward"
		outcomeField    = "结果/outcome"
		confidenceField = "置信度/confidence"
		botField        = "机器人/bot"
		analysisField   = "分析类型/analysis_type"
	)
	pick := func(keys ...string) any {
		for _, k := range keys {
			if v := fm[k]; v != nil && str(v) != "" {
				return v
			}
		}
		return ""
	}
	d := pick("date")
	if str(d) == "" {
		d = date
	}
	return map[string]any{"symbol_raw": pick(tickerField, "ticker"), "date": d, "direction": pick(directionField, "direction"), "entry_price": pick(entryField, "entry_price"), "stop_loss": pick(stopField, "stop_loss"), "take_profit": pick(targetField, "take_profit"), "risk_reward": pick(riskRewardField, "risk_reward"), "outcome": pick(outcomeField, "outcome"), "confidence": pick(confidenceField, "confidence"), "analysis_type": pick(botField, analysisField, "analysis_type")}
}

type renderedNote struct {
	fields        map[string]any
	md, hash, key string
}

func renderNote(uid string, c map[string]any, body, stable string) (renderedNote, error) {
	fields, e := validateNote(c)
	if e != nil {
		return renderedNote{}, e
	}
	md := canonicalMD(fields, body)
	sum := sha256.Sum256([]byte(md))
	hash := hex.EncodeToString(sum[:])
	if stable == "" {
		stable = hash
	}
	if len(stable) > 6 {
		stable = stable[:6]
	}
	return renderedNote{fields, md, hash, "notes/" + uid + "/" + str(fields["date"]) + "_" + str(fields["symbol"]) + "_" + stable + ".md"}, nil
}
