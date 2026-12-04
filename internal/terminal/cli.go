package terminal

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"kairotrade/internal/core"
)

type options struct {
	prompt, profile, root, provider, model, base, symbol, resume, lang string
	json, noColor, noBrowser, noMotion, research, version              bool
}

type workspace struct {
	lang                                        core.Language
	config                                      Config
	store                                       *Store
	runtime                                     *Runtime
	session                                     Session
	keyboard                                    *keyboard
	columnsHint                                 int
	out, errOut                                 io.Writer
	json, color, motion, noBrowser, interactive bool
}

var presets = []struct{ id, base, model, keyEnv string }{
	{"deepseek", "https://api.deepseek.com", "deepseek-flash", "DEEPSEEK_API_KEY"},
	{"openai", "https://api.openai.com/v1", "", "OPENAI_API_KEY"},
	{"openrouter", "https://openrouter.ai/api/v1", "", "OPENROUTER_API_KEY"},
	{"kimi", "https://api.moonshot.cn/v1", "", "MOONSHOT_API_KEY"},
	{"qwen", "https://dashscope.aliyuncs.com/compatible-mode/v1", "", "DASHSCOPE_API_KEY"},
	{"qwen-intl", "https://dashscope-intl.aliyuncs.com/compatible-mode/v1", "", "DASHSCOPE_API_KEY"},
}

var usage = core.Copy(`KairoTrade CLI — 终端投资研究工作台

用法
  kairo                         打开交互工作台
  kairo login [chatgpt|claude]   连接本人的订阅
  kairo logout [chatgpt|claude]  断开本机连接
  kairo -p "问题"               单次聊天
  kairo research AAPL "问题"    运行股票研究
  kairo resume [会话ID]         恢复最近或指定会话
  kairo sessions                列出本 profile 的会话
  kairo models                  查看模型连接
  kairo status                  检查本机连接状态

选项
  --provider chatgpt|claude|byok|deepseek|openai|openrouter|kimi|qwen|qwen-intl
  --lang en|zh
  --model 模型名称   --base-url 服务地址
  --symbol 股票代码 --profile 名称
  --resume last|会话ID --config-dir 目录 --json --no-color --no-motion --no-browser

API 密钥通过 KAIRO_API_KEY 或所选服务商的环境变量提供，不放在命令参数中。
订阅和个人 API 均由各自账户计费。
`, `KairoTrade CLI — Market research in your terminal

Usage
  kairo                         Open the interactive workspace
  kairo login [chatgpt|claude]   Connect a subscription
  kairo logout [chatgpt|claude]  Disconnect a local subscription
  kairo -p "question"            Ask one question
  kairo research AAPL "question" Research a ticker
  kairo resume [session-id]     Resume a session
  kairo sessions               List sessions in this profile
  kairo models                 List model connections
  kairo status                 Check connection status

Options
  --provider chatgpt|claude|byok|deepseek|openai|openrouter|kimi|qwen|qwen-intl
  --lang en|zh
  --model name      --base-url address
  --symbol ticker   --profile name
  --resume last|session-id --config-dir directory --json --no-color --no-motion --no-browser

Set KAIRO_API_KEY or the connection's API key environment variable.
Subscription and API usage are billed to your own account.
`)

func isTerminal(reader any) bool {
	f, ok := reader.(*os.File)
	if !ok {
		return false
	}
	terminal := terminalFD(f.Fd())
	runtime.KeepAlive(f)
	return terminal
}

func Run(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer, version string) (result error) {
	locale := os.Getenv("LC_ALL")
	if locale == "" {
		locale = os.Getenv("LANG")
	}
	locale, _, _ = strings.Cut(locale, ".")
	locale, _, _ = strings.Cut(locale, "@")
	lang := core.LanguageForTag(strings.ReplaceAll(locale, "_", "-"))
	defer func() {
		if message, ok := result.(core.Bilingual); ok {
			result = errors.New(message.Text(lang))
		}
	}()
	var o options
	flags := flag.NewFlagSet("kairo", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	flags.StringVar(&o.prompt, "p", "", "Prompt")
	flags.StringVar(&o.prompt, "prompt", "", "Prompt")
	flags.StringVar(&o.profile, "profile", "default", "Local profile")
	flags.StringVar(&o.root, "config-dir", "", "Private configuration directory")
	flags.StringVar(&o.provider, "provider", "", "Model connection")
	flags.StringVar(&o.lang, "lang", "", "Response language")
	flags.StringVar(&o.model, "model", "", "API model")
	flags.StringVar(&o.base, "base-url", "", "API base URL")
	flags.StringVar(&o.symbol, "symbol", "", "Ticker")
	flags.StringVar(&o.resume, "resume", "", "Session ID or last")
	flags.BoolVar(&o.research, "research", false, "Run research")
	flags.BoolVar(&o.json, "json", false, "Print a JSON result")
	flags.BoolVar(&o.noColor, "no-color", false, "Disable ANSI color")
	flags.BoolVar(&o.noMotion, "no-motion", false, "Disable thinking animation")
	flags.BoolVar(&o.noBrowser, "no-browser", false, "Print the sign-in URL without opening a browser")
	flags.BoolVar(&o.version, "version", false, "Print version")
	parseErr := flags.Parse(interspersedArgs(flags, args))
	if !core.ValidLanguage(o.lang) {
		return core.Copy("语言请选择 en 或 zh。", "Choose en or zh for --lang.")
	}
	if o.lang != "" {
		lang = core.LanguageForTag(o.lang)
	}
	ctx = core.WithLanguage(ctx, lang)
	if err := parseErr; err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(out, usage.Text(lang))
			return nil
		}
		return err
	}
	if o.version {
		fmt.Fprintln(out, "kairo", version)
		return nil
	}
	positional := flags.Args()
	action := ""
	if len(positional) > 0 {
		action, positional = positional[0], positional[1:]
	}
	if ((action == "login" || action == "logout" || action == "resume") && len(positional) > 1) ||
		((action == "status" || action == "sessions") && len(positional) != 0) {
		return core.Copy("命令参数过多，运行 kairo --help 查看用法", "Too many arguments. Run kairo --help for usage.")
	}
	if action == "help" {
		fmt.Fprint(out, usage.Text(lang))
		return nil
	}
	if action == "models" {
		printModels(out, lang)
		return nil
	}
	switch action {
	case "", "login", "logout", "status", "sessions":
	case "resume":
		o.resume = "last"
		if len(positional) > 0 {
			o.resume = positional[0]
		}
	case "chat":
		o.prompt = strings.Join(positional, " ")
	case "research":
		if len(positional) < 2 {
			return core.Copy("用法：kairo research AAPL \"研究问题\"", "Usage: kairo research AAPL \"research question\"")
		}
		o.research, o.symbol, o.prompt = true, positional[0], strings.Join(positional[1:], " ")
	default:
		return core.Copy("未知命令，运行 kairo --help 查看用法", "Unknown command. Run kairo --help for usage.")
	}
	pipedPrompt := (action == "" || action == "chat") && !isTerminal(in)
	if o.json && o.prompt == "" && action != "status" && action != "sessions" && !pipedPrompt {
		return core.Copy("--json 需要 -p、chat 或 research；交互模式使用普通终端输出", "Use --json with -p, chat, or research.")
	}
	store, config, err := OpenStore(o.root, o.profile)
	if err != nil {
		return err
	}
	defer store.Close()
	if o.provider != "" {
		if err := selectProvider(&config, o.provider); err != nil {
			return err
		}
	}
	if o.model != "" {
		config.Model = strings.TrimSpace(o.model)
	}
	if o.base != "" {
		config.BaseURL = strings.TrimRight(strings.TrimSpace(o.base), "/")
	}
	if err := validConfig(config); err != nil {
		return err
	}
	if err := store.SaveConfig(config); err != nil {
		return err
	}
	w := &workspace{lang: lang, store: store, config: config, out: out, errOut: errOut, json: o.json, noBrowser: o.noBrowser,
		motion: !o.noMotion && os.Getenv("KAIRO_REDUCED_MOTION") != "1",
		color:  !o.noColor && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && isTerminal(out)}
	if err := w.newSession(); err != nil {
		return err
	}
	if o.resume != "" {
		if err := w.resume(o.resume); err != nil {
			return err
		}
	}
	if action == "sessions" {
		return w.listSessions()
	}
	w.runtime, err = StartRuntime(ctx, store, config)
	if err != nil {
		return err
	}
	defer w.runtime.Close()
	switch action {
	case "login", "logout":
		provider := config.Provider
		if len(positional) > 0 {
			provider = positional[0]
		}
		if action == "login" {
			return w.login(ctx, provider)
		}
		return w.logout(ctx, provider)
	case "status":
		return w.status(ctx)
	}
	if o.prompt == "" && !isTerminal(in) {
		data, err := io.ReadAll(io.LimitReader(in, 16385))
		if err != nil {
			return err
		}
		if len(data) > 16384 {
			return core.Copy("输入不能超过 16 KiB", "Limit your input to 16 KiB.")
		}
		o.prompt = strings.TrimSpace(string(data))
		if o.prompt == "" {
			return core.Copy("请输入问题，或运行 kairo --help", "Enter a question or run kairo --help.")
		}
	}
	if o.prompt != "" {
		return w.ask(ctx, o.prompt, o.symbol, o.research)
	}
	w.interactive = true
	w.banner(version, o.profile)
	inputCtx, stopInput := context.WithCancel(ctx)
	defer stopInput()
	var input <-chan inputLine
	if file, ok := in.(*os.File); ok && isTerminal(file) && isTerminal(out) && os.Getenv("TERM") != "dumb" {
		w.keyboard = &keyboard{file: file}
	} else {
		input = inputLines(inputCtx, in)
	}
	for {
		w.prompt()
		var next inputLine
		if w.keyboard != nil {
			next = w.keyboard.line(ctx, w)
		} else {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case next = <-input:
			}
		}
		if next.end {
			fmt.Fprintln(out)
			return next.err
		}
		line := strings.TrimSpace(next.text)
		if line == "" {
			continue
		}
		if line == "/quit" || line == "/exit" {
			return nil
		}
		if strings.HasPrefix(line, "/") {
			err = w.command(ctx, line)
		} else {
			err = w.ask(ctx, line, o.symbol, false)
		}
		if err != nil {
			fmt.Fprintln(errOut, w.paint("31", "  "+safeText(core.ErrorText(w.lang, err))))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func interspersedArgs(flags *flag.FlagSet, args []string) []string {
	var options, positional []string
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			positional = append(positional, args[index+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		options = append(options, arg)
		name, _, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		field := flags.Lookup(name)
		if field != nil && !hasValue {
			boolean, ok := field.Value.(interface{ IsBoolFlag() bool })
			if (!ok || !boolean.IsBoolFlag()) && index+1 < len(args) {
				index++
				options = append(options, args[index])
			}
		}
	}
	return append(append(options, "--"), positional...)
}

type inputLine struct {
	text string
	end  bool
	err  error
}

func inputLines(ctx context.Context, in io.Reader) <-chan inputLine {
	lines := make(chan inputLine)
	go func() {
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 4096), 16384)
		for scanner.Scan() {
			select {
			case lines <- inputLine{text: scanner.Text()}:
			case <-ctx.Done():
				return
			}
		}
		var err error
		if scanner.Err() != nil {
			err = core.Copy("读取输入失败或单次问题超过 16 KiB", "Could not read the question. Keep each question within 16 KiB.")
		}
		select {
		case lines <- inputLine{end: true, err: err}:
		case <-ctx.Done():
		}
	}()
	return lines
}
