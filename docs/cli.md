# Terminal workspace

`kairo` is the local investment-research client for macOS and Linux. It provides
interactive chat, symbol research, one-shot prompts, streaming responses,
interruptible requests and private session resume. It does not edit project files
or execute model-generated commands.

## Startup

Build with Go 1.26 or later. The repository launcher uses the pinned Go 1.27.4 toolchain.

```sh
sh scripts/build-cli.sh
sh scripts/install-cli.sh
kairo
```

The compiled binary runs outside the repository with no Go, Node, Python, Redis or
web server installation. Research references are embedded. From a source checkout,
`npm run cli -- <arguments>` or `sh scripts/kairo.sh <arguments>` runs the same client.
The installer copies the binary to `$HOME/.local/bin` without changing shell settings.
If that directory is absent from PATH, it prints the required shell command.
Set `KAIRO_INSTALL_DIR` to choose another installation directory. Existing commands
are never overwritten automatically.

## Terminal interface

Interactive terminals show a compact welcome panel, a connection prompt and
streaming Markdown headings, emphasis, lists and code blocks.
In the prompt, Left/Right edit the current line, Up/Down recall local input history,
Home/End move to line boundaries, and Ctrl+U clears text before the cursor. Pasted
line breaks become spaces and do not execute commands automatically.
The interface preserves scrollback and uses the terminal's existing background.
Narrow windows use a compact layout. Plain text and JSON output remain unstyled.

Use `--no-color` or `NO_COLOR=1` for plain text. Use `--no-motion` or
`KAIRO_REDUCED_MOTION=1` to replace the thinking animation with a static message.
Color is never the only indicator of connection state.
Keyboard controls remain available without color. `TERM=dumb` uses canonical
line input. Ordinary input, including numbers, is sent as chat.

## Distribution

```sh
sh scripts/package-cli.sh 0.1.3-dev
```

This creates four archives under `dist/cli/0.1.3-dev`: Apple Silicon and Intel
macOS, plus ARM64 and x86-64 Linux. Each contains only the executable, installer
and usage documents. `SHA256SUMS` records archive checksums. No local account,
history, credential, environment file or server configuration is packaged.

Send the matching archive and checksum to each recipient. After extracting it,
they run `sh install.sh`, `kairo login chatgpt`, then `kairo`. Every recipient
authorizes their own account; model eligibility is still provider-controlled.
Use separate OS accounts for separate people on a shared computer. macOS builds
are currently unsigned and may require explicit approval in Privacy & Security.
Packaging does not upload assets or publish a GitHub Release.

## Browser subscription

```sh
./.bin/kairo login chatgpt
./.bin/kairo
```

The first command opens the official browser consent flow and waits for its
loopback callback. The second starts chat using the saved profile's connection.
Inside the workspace, `/login chatgpt` performs the same authorization. Use
`--no-browser` to open the printed authorization URL manually on the same computer.
No API key or existing local subscription credential file is required. Eligibility and remaining
quota are set by the subscription provider. A completed inference confirms access.
Failed authorization now displays a bounded diagnostic code in the browser and
terminal, without raw provider descriptions, authorization codes, tokens or callback URLs. Cancelled
or failed reauthorization preserves a previously working connection. Retry with
`kairo login chatgpt`; do not reload a used callback URL.
The issued application registration is saved before exchanging the authorization
code and reused after a failed exchange or restart. On `invalid_grant`, the CLI
opens at most one fresh authorization attempt, with new state, nonce and PKCE.
It never resubmits the rejected code. A second failure stops and reports the error.

## CLI subscription

Install the supported official client, run `claude auth login`, then connect the terminal workspace.

```sh
./.bin/kairo login claude
./.bin/kairo
```

KairoTrade stores the profile's consent and a hash of the CLI identity. The official
client retains its credentials. A changed CLI login stops inference until an explicit
reconnection. The existing restricted CLI adapter disables tools, MCP, hooks,
inherited provider credentials and transcript persistence. Logout clears the profile
binding while keeping the official client signed in.

## Personal API

Provide the key through a private environment variable.

```sh
read -rs KAIRO_API_KEY
export KAIRO_API_KEY
./.bin/kairo --provider qwen --model YOUR_API_MODEL
unset KAIRO_API_KEY
```

| Provider | Key variable | Model |
|---|---|---|
| `deepseek` | `DEEPSEEK_API_KEY` | Defaults to `deepseek-flash` |
| `openai` | `OPENAI_API_KEY` | Explicit `--model` |
| `openrouter` | `OPENROUTER_API_KEY` | Explicit `--model` |
| `kimi` | `MOONSHOT_API_KEY` | Explicit `--model` |
| `qwen`, `qwen-intl` | `DASHSCOPE_API_KEY` | Explicit `--model`; use the matching region's key |
| `byok` | `KAIRO_API_KEY` | Explicit `--base-url` and `--model` |

`KAIRO_API_KEY` overrides the selected preset's variable. Custom endpoints never
inherit another provider's key. Use HTTPS destinations and reserve HTTP for loopback models.
The client rejects redirects. The `kimi`, `qwen` and `qwen-intl` presets require standard API
credentials. Personal subscription and API requests use the connected account's quota.

## Commands

| Interactive command | Behavior |
|---|---|
| `/login [chatgpt\|claude]` | Connect a personal subscription |
| `/logout [chatgpt\|claude]` | Disconnect the selected subscription |
| `/model` | List connections |
| `/model qwen MODEL` | Switch connection and start a fresh chat |
| `/research AAPL QUESTION` | Research a symbol with available evidence |
| `/status` | Read local connection state without paid inference |
| `/new` | Start a fresh session |
| `/sessions`, `/resume [ID]` | List or resume local sessions |
| `/help`, `/quit` | Help or exit |

Ordinary input is continuous chat; `/research` uses the default research prompt.
`Ctrl+C` cancels the active request; `Ctrl+D` exits at the prompt. Output is streamed
when the provider adapter emits it. The browser subscription adapter buffers text
until the completion event. Switching connections clears the active chat context
so a new provider does not automatically receive a prior provider's conversation.

## Scripts

```sh
./.bin/kairo -p "Explain the evidence needed to evaluate a price breakout"
./.bin/kairo research AAPL "Check downside scenarios"
./.bin/kairo --research -p "Describe available inflation observations"
./.bin/kairo --resume last -p "Which assumptions still need verification?"
./.bin/kairo -p "Summarize the known facts" --json
printf '%s\n' 'Explain market evidence' | ./.bin/kairo --json
```

Flags may appear before or after a subcommand. `--` protects literal text beginning
with a dash. Successful `--json` prompts return one JSON object on stdout with
`sessionId`, `provider`, `answer`, `warnings` and `complete`; diagnostics go to
stderr. `kairo status --json` and `kairo sessions --json` print their own objects.
Failures return a nonzero exit status, never a success object.

`--lang en|zh` sets the language of the client's messages and of the answers it
requests. It accepts `en`, `zh` or a tag such as `zh-CN`; another language is rejected. Without it, the client reads `LC_ALL`, then
`LANG`: a Chinese locale gives Chinese, anything else, including an unset variable,
gives English.

## Storage

| Platform | Default profile directory |
|---|---|
| macOS | `~/Library/Application Support/kairotrade/profiles/default` |
| Linux | `$XDG_CONFIG_HOME/kairotrade/profiles/default`, normally `$HOME/.config/kairotrade/profiles/default` |

`--profile NAME` separates settings, authorization and history. `--config-dir PATH`
selects a different private root. Profiles are protected by an OS file lock; another
process must use another profile. Locks release on exit or crash.

Configuration, sessions and OAuth credentials use private directories and owner-only
files. API keys are never saved by the CLI. Only completed question/reply pairs enter
history; failed or cancelled responses remain unsaved. Sessions are bounded to
32 rounds and 512 KB of request context; `/new` starts a fresh session. Legacy
role and focus fields in saved profiles or sessions are ignored when loading.

The CLI does not load `.env` files, import browser sessions, sync website history or
use the site's default model secret. Profiles are local organization, not a security
boundary against someone using the same OS account; separate people should use
separate OS accounts.

The temporary listener binds only `127.0.0.1` on a random port. Only the PKCE callback
is public. Other routes require an ephemeral process capability and enforce the
local profile identity. Model output is stripped of terminal control characters;
it is never interpreted as a command.

## Validation

Tests use fake provider credentials and loopback fixtures. They cover standalone
execution outside the checkout, private profiles, process locking, embedded
knowledge, session resume, completion handling, real interrupt cancellation,
manual login completion/cancellation and the existing local subscription guards.
Real subscription inference and account eligibility require the user's own login.
