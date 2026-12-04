package scan

import (
	"os"
	"strings"
	"testing"
)

func TestGuardTraditionalTableEntries(t *testing.T) {
	raw, err := os.ReadFile("testdata/guard_traditional.tsv")
	if err != nil {
		t.Fatal(err)
	}
	inverse := map[rune]rune{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		simplified := []rune(fields[0])[0]
		for _, form := range fields[1:] {
			traditional := []rune(form)[0]
			if got := normalizeCommentText(form); got != string(simplified) {
				t.Errorf("dictionary fold %s: want %s, got %s", form, string(simplified), got)
			}
			inverse[simplified] = traditional
		}
	}
	for _, words := range [][]string{{chineseNumerals}, chineseTradeWords, chinesePositionWords, chineseAdviceTargets, advicePrefixes, directAdvicePrefixes, chineseCompounds, thirdPartySubjects, thirdPartyModifiers, englishTradeWords, englishNewsWords, ratingWords, ratingLabels, earningsWords, singletonInstructions, percentageUnits, chineseMagnitudes, englishMagnitudes, chineseTimeUnits, englishTimeUnits, chineseCountUnits, chineseUnitCollisions, englishCountAdjectives, englishCountUnits, chineseNumeralExceptions, numberNamePrefixes, calendarMonthNames, earningsComparisonConnectors, earningsValueLinks, modelSuffixes, chineseCurrencyNames, chineseCurrencyUnits, englishCurrencyWords} {
		for _, word := range words {
			traditional := strings.Map(func(r rune) rune {
				if v, ok := inverse[r]; ok {
					return v
				}
				return r
			}, word)
			if got := normalizeCommentText(traditional); got != normalizeCommentText(word) {
				t.Errorf("table entry %q -> %q folds to %q", word, traditional, got)
			}
			if unsafeCommentText(word, guardTestBand) != unsafeCommentText(traditional, guardTestBand) {
				t.Errorf("table entry verdict differs: %q / %q", word, traditional)
			}
		}
	}
}
