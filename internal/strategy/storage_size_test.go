package strategy

import (
	"math"
	"testing"
)

func TestRenderedDefinitionSizeMatchesJSONB(t *testing.T) {
	for _, value := range []float64{0, -1e-300, 1e300, 5e-324, math.MaxFloat64} {
		d := simple()
		d.Params["number"] = value
		d.Source.Author = `quoted \"1e300,: <>&`
		size, err := renderedDefinitionSize(d)
		if err != nil || size != len(jsonbJSON(t, d)) {
			t.Fatal(value, size, len(jsonbJSON(t, d)), err)
		}
	}
	d := simple()
	d.Params["not_finite"] = math.NaN()
	if _, err := renderedDefinitionSize(d); err == nil {
		t.Fatal("non-JSON definition accepted")
	}
}
