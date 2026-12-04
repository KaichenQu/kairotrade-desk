package ai

// evidenceSpec describes one public source: its kind, context key, ticker requirement and item cap.
type evidenceSpec struct {
	kind        string
	key         string
	needsSymbol bool
	limit       int
}

var researchEvidence = []evidenceSpec{
	{kind: "cot", key: "cot", limit: 6},
	{kind: "fundamental", key: "filings", needsSymbol: true, limit: 6},
	{kind: "events-news", key: "news", limit: 6},
	{kind: "macro", key: "macro", limit: 6},
	{kind: "calendar", key: "calendar"},
}
