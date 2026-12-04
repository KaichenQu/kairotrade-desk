package core

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHostTableStaysBoundedAndKeepsPinnedAndFailingHosts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		maxHosts int
		hosts    int
	}{{"bound well below the flood", 8, 1000}, {"bound equal to the default", maxUpstreamHosts, 1000}} {
		t.Run(tc.name, func(t *testing.T) {
			u, _, _ := testUpstream(UpstreamPolicy{MaxConcurrent: 4, FailureThreshold: 1, FailureWindow: time.Minute, OpenDuration: time.Hour})
			u.maxHosts = tc.maxHosts
			call := func(host string, next roundTripFunc) (*http.Response, error) {
				return u.Transport(next, UpstreamCall{}).RoundTrip(httptest.NewRequest("POST", "https://"+host+"/", strings.NewReader("{}")))
			}
			pinned, err := call("pinned.test", ok200)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = call("failing.test", func(*http.Request) (*http.Response, error) { return nil, errors.New("down") })
			pinnedEntry := u.host("pinned.test")
			for i := 0; i < tc.hosts; i++ {
				resp, err := call(fmt.Sprintf("ws%d.cn-beijing.maas.aliyuncs.com", i), ok200)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
			}
			u.mu.Lock()
			size, kept, failing := len(u.hosts), u.hosts["pinned.test"] == pinnedEntry, u.hosts["failing.test"] != nil
			u.mu.Unlock()
			if size > u.maxHosts || !kept || !failing {
				t.Fatal("table", size, "pinned kept", kept, "failing kept", failing)
			}
			if len(pinnedEntry.gate) != 1 {
				t.Fatal("pinned host lost its held slot")
			}
			if _, err := call("failing.test", ok200); !errors.Is(err, ErrCircuitOpen) {
				t.Fatal("failing host's open circuit was forgotten", err)
			}
			_ = pinned.Body.Close()
			u.mu.Lock()
			users := pinnedEntry.users
			u.mu.Unlock()
			if len(pinnedEntry.gate) != 0 || users != 0 {
				t.Fatal("closing the body did not unpin the host", users)
			}
		})
	}
}
