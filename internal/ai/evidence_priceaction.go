package ai

import (
	"kairotrade/internal/core"
	"kairotrade/internal/priceaction"
)

// addPriceAction attaches the local price-action reading for the supplied daily bars.
func addPriceAction(context M, rawBars any, input ResearchInput, asOf any, send func(M)) {
	lang := core.Language(input.Lang)
	pa := priceaction.Analyze(rawBars, false, lang)
	pa["dataOrigin"] = "yahoo_daily"
	pa["symbol"] = input.Symbol
	pa["interval"] = "1d"
	pa["asOf"] = asOf
	context["priceAction"] = pa
	if boolean(pa["available"]) {
		send(M{"source": M{"id": "price-action-handbook", "label": lang.Text("本地价格行为规则", "Price-action rules"), "asOf": nil}})
	}
}
