# knowledge/

Price-action rules loaded by `internal/ai/service.go` at boot.

- The API server (`cmd/kairotrade`) reads `patrol-l1/` from disk at startup: `KNOWLEDGE_DIR`, default `knowledge/patrol-l1` under the app root. If a file is missing, chat and signal requests answer 503 and the health check reports the rules as not ready.
- The terminal client (`cmd/kairo`) embeds `patrol-l1/` in its binary and ignores `KNOWLEDGE_DIR`.
- `calendar/` holds the reviewed official release schedule, embedded at build time (`knowledge/assets.go`); `KNOWLEDGE_DIR` does not apply to it.
