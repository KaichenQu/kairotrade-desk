package scan

import (
	"context"
	"net/http"
	"net/url"
	"sync/atomic"

	"kairotrade/internal/core"
	"kairotrade/internal/market"
)

type finnhubStatusKey struct{}
type finnhubStatus struct {
	code      atomic.Int32
	attempted atomic.Bool
}
type finnhubFailure struct {
	status    int
	attempted bool
}

func (e finnhubFailure) Error() string   { return "scan provider unavailable" }
func (e finnhubFailure) StatusCode() int { return e.status }

type finnhubTransport struct{ base http.RoundTripper }

func (t finnhubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	result, _ := r.Context().Value(finnhubStatusKey{}).(*finnhubStatus)
	if result != nil {
		result.attempted.Store(true)
	}
	response, err := t.base.RoundTrip(r)
	if result != nil && response != nil {
		result.code.Store(int32(response.StatusCode))
	}
	return response, err
}

// NewFinnhubReader retains HTTP status without changing the shared market
// gateway's credential pacing, cooldown keys or public error contract.
func NewFinnhubReader(app *core.App) FinnhubReader {
	source := app.Client
	if source == nil {
		source = http.DefaultClient
	}
	client := *source
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = finnhubTransport{base: base}
	gateway := market.New(&core.App{Env: app.Env, Cache: app.Cache, Client: &client, Logger: app.Logger})
	return func(ctx context.Context, path string, q url.Values, out any) error {
		result := &finnhubStatus{}
		err := gateway.FinnhubJSON(context.WithValue(ctx, finnhubStatusKey{}, result), path, q, out)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return finnhubFailure{status: int(result.code.Load()), attempted: result.attempted.Load()}
		}
		return nil
	}
}
