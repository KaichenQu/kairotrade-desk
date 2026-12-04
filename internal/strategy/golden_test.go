package strategy

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
)

// Generated on darwin/arm64. Every architecture must preserve the complete JSON
// result, including the low bits of ATR, stop and target, not only trade classes.
var resultHashes = map[string]string{
	"core/1":    "cf0777f4be3979511a5b7997d2389e3d18de61ae656eb1aacbd5c92a5e1f2470",
	"core/17":   "d7b5f1e20008cd90099d824514c72f826857114c3823f5fee3c4460db7a93ae2",
	"core/40":   "e23916669828ef2b964a19f400bb0ed0062951ed027a62ae5b6f293c6b64ce64",
	"fusion/1":  "0c5c64c336741078aa41e0d98d7b53b1fc96264beea3a5da6cca1e41062d69b4",
	"fusion/17": "40087ea4c1472795180137f7bdd6e926f1bcad91369ae14c3e43ce5e4dac3f5d",
	"fusion/40": "393406cccb688872e5ee29669045b07a99ddd8358b22d040d0582febc5d9fbcf",
}

// The public JSON schema now adds Stable and names the current ATR RiskATR.
// Preserve every original numerical golden via an explicit old-wire projection,
// and independently pin the complete current wire representation below.
var resultWireHashes = map[string]string{
	"core/1": "5858a70fa7f4857dde0f6773eb3d7ec46bb39f18b649c7a57a4d28dffd5af8a0", "core/17": "cf3090ebf02f5db34668e589240679027c67edc747f841bc3c682279d292f35d", "core/40": "f8f708fb14ec711428b06c7a291605091faee0592bf4491236929ac79ec04f17",
	"fusion/1": "ff1f6c7b0ed47ad3334c089374578b94f1010489ff79d05074bc842539254b69", "fusion/17": "1bc6bcb56fee973adde263bdcc83d7ba6015ad0ab567ab02b093814d68598a6d", "fusion/40": "3eb2380184d581fc2d9c8621abba90e4803798b1252742e7ad06e3615ac533e5",
}

func TestGoldenResultHashes(t *testing.T) {
	for _, fusion := range []bool{false, true} {
		name := "core"
		d := CoreV2()
		if fusion {
			name = "fusion"
			d = fusionDefinition(t)
		}
		for _, seed := range []int64{1, 17, 40} {
			key := fmt.Sprintf("%s/%d", name, seed)
			result, err := Evaluate(d, generatedBars(18000, seed))
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			wireHash := fmt.Sprintf("%x", sha256.Sum256(encoded))
			if wireHash != resultWireHashes[key] {
				t.Errorf("%s wire_sha256=%s expected=%s", key, wireHash, resultWireHashes[key])
			} else {
				t.Logf("%s wire_sha256=%s", key, wireHash)
			}
			// These completed fixtures have no Pending record, so removing its
			// old constant marker cannot affect their legacy representation.
			if result.State.Pending != nil {
				t.Fatal("legacy golden fixture unexpectedly ends pending")
			}
			suffix := []byte(fmt.Sprintf(",\"stable\":%d}", result.Stable))
			if !bytes.HasSuffix(encoded, suffix) {
				t.Fatal("unexpected Result field order")
			}
			legacy := append(bytes.TrimSuffix(encoded, suffix), '}')
			legacy = bytes.ReplaceAll(legacy, []byte(`"risk_atr":`), []byte(`"atr":`))
			got := fmt.Sprintf("%x", sha256.Sum256(legacy))
			if got != resultHashes[key] {
				t.Errorf("%s sha256=%s expected=%s", key, got, resultHashes[key])
			} else {
				t.Logf("%s sha256=%s", key, got)
			}
		}
	}
}
