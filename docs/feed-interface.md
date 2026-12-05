# Market-data feed interface

Set `TV_SERVICE_URL` on the Go server to the base URL of your market-data service. The API makes
server-to-server GET requests to the paths below. Keep the feed on a private network or loopback.
The Go client does not send a feed credential.

## Routes

| Route | Query | Success |
| --- | --- | --- |
| `/history` | `symbol`, `exchange`, `interval`, `n_bars` as a positive integer | HTTP 200 JSON with a `bars` array. The reference shape also echoes `symbol`, `exchange`, and `interval`. |
| `/live` | `symbol`, `exchange`, `interval` | HTTP 200 with `Content-Type: text/event-stream`. Send each bar as a UTF-8 JSON object, prefixed with `event: bar` and `data:` on separate lines, ending with a blank line. Flush events as they arrive. |
| `/token` | None | HTTP 200 JSON with `authenticated` and `valid` booleans and a `source` string. Include optional `expires_at` (ISO 8601) and `expires_in_seconds` (integer) when known. Return status fields only. |
| `/health` | None | A timely HTTP 200 JSON response with `{"status":"ok"}` when healthy. An optional `"state":"degraded"` beside it makes `/readyz` report the feed as degraded and counts toward its feed alert. Include `startedAt`, the process start as a UTC ISO 8601 time, so the API can count restarts. |

Recognized intervals are `1m`, `3m`, `5m`, `15m`, `30m`, `45m`, `1h`, `2h`, `3h`,
`4h`, `1d`, `1w`, and `1M`. Keep the case distinction between minutes and months.
Use the requested instrument and interval rather than returning a neighboring series.

## Bars

Return an ISO 8601 timestamp with timezone and finite numeric OHLCV values. Sort history from
earliest to latest. Stop a live subscription on disconnect. An SSE comment such as
`: keepalive` every 15 seconds keeps an idle stream open. The Go API closes upstream connections
with no incoming bytes for 45 seconds.

```json
{
  "symbol": "DEMO",
  "exchange": "EXAMPLE",
  "interval": "5m",
  "bars": [
    {"time":"2026-01-05T15:00:00Z","open":100,"high":102,"low":99,"close":101,"volume":200}
  ]
}
```

## Empty results and errors

Use `{"bars":[]}` with HTTP 200 when a valid history query has no bars. HTTP 400, 404, and 422
also mean the query has no usable bars. HTTP 429 triggers a cooldown. HTTP 5xx, connection
failures, and timeouts signal feed unavailability. The Go history client gives each feed request
up to 20 seconds. When a live subscription cannot start, return HTTP 503 before sending SSE
headers. The browser receives HTTP 502 with the Go API's `FEED_UNAVAILABLE` code.

The Go server starts without the feed. Eligible daily stock bars can still be populated from
the built-in daily fallback. A signed-in intraday request without stored bars receives HTTP 503 `SNAPSHOT_PENDING`. The live endpoint reports that the feed is unavailable.
