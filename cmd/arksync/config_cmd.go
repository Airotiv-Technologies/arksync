package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"arksync/internal/i18n"
	"arksync/internal/rommclient"
)

// discoverTimeout bounds "config users"'s network calls (CurrentUser,
// ListUsers) — short, since these are quick metadata lookups, not a sync.
const discoverTimeout = 10 * time.Second

// cmdConfig dispatches `config`'s subcommands: show, init, set-token, users
// (LIN01.1). There is no bare `arksync config` behavior — a subcommand is
// required, same as `watch`.
func cmdConfig(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, i18n.T().UsageConfig)
		return ExitGeneralError
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "show":
		return cmdConfigShow(rest, stdout, stderr)
	case "init":
		return cmdConfigInit(rest, stdout, stderr, stdin)
	case "set-token":
		return cmdConfigSetToken(rest, stdout, stderr, stdin)
	case "users":
		return cmdConfigUsers(rest, stdout, stderr, stdin)
	default:
		fmt.Fprintf(stderr, i18n.T().MsgUnknownSubcommandFmt+"\n", "config", sub, "show, init, set-token, users")
		return ExitGeneralError
	}
}

// maskToken renders a token as a partial, non-reconstructible preview —
// SECURITY.md section 1 ("the token must never appear in ... --json output
// ... in full"). Example: "rmm_abc123...the-rest" -> "rmm_****...rest".
func maskToken(token string) string {
	if token == "" {
		return "(none)"
	}
	const (
		prefix   = "rmm_"
		tailLen  = 4
		minShown = len(prefix) + tailLen
	)
	if len(token) <= minShown {
		return "****"
	}
	head := prefix
	if !strings.HasPrefix(token, prefix) {
		head = token[:4]
	}
	return head + "****..." + token[len(token)-tailLen:]
}

// loadConfigOrDefault resolves path (falling back to
// rommclient.DefaultConfigPath if empty) and loads it, returning the
// resolved path alongside the config so callers can report it.
func loadConfigOrDefault(path string) (string, *rommclient.Config, error) {
	if path == "" {
		var err error
		path, err = rommclient.DefaultConfigPath()
		if err != nil {
			return "", nil, err
		}
	}
	cfg, err := rommclient.LoadConfig(path)
	if err != nil {
		return "", nil, err
	}
	return path, cfg, nil
}

func cmdConfigShow(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("config show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var configPath string
	var jsonOutput bool
	fs.StringVar(&configPath, "config", "", "path to the credential config file (default: the platform config dir)")
	fs.BoolVar(&jsonOutput, "json", false, "emit machine-readable JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}

	t := i18n.T()
	path, cfg, err := loadConfigOrDefault(configPath)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		fmt.Fprintln(stderr, t.HintConfigInitURL)
		return ExitConfigError
	}

	if jsonOutput {
		out := map[string]any{
			"path":               path,
			"url":                cfg.URL,
			"token_masked":       maskToken(cfg.Token),
			"device_id":          cfg.DeviceID,
			"pinned_cert_path":   cfg.PinnedCertPath,
			"pinned_cert_sha256": cfg.PinnedCertSHA256,
		}
		_ = writeJSON(stdout, out)
		return ExitSuccess
	}

	fmt.Fprintf(stdout, t.LineConfigFileFmt+"\n", path)
	fmt.Fprintf(stdout, t.LineRommURLFmt+"\n", cfg.URL)
	fmt.Fprintf(stdout, t.LineTokenFmt+"\n", maskToken(cfg.Token))
	if cfg.DeviceID != "" {
		fmt.Fprintf(stdout, t.LineDeviceIDFmt+"\n", cfg.DeviceID)
	} else {
		fmt.Fprintln(stdout, t.LineDeviceIDNotRegistered)
	}
	if cfg.PinnedCertPath != "" {
		fmt.Fprintf(stdout, t.LinePinnedCertPathFmt+"\n", cfg.PinnedCertPath)
	}
	if cfg.PinnedCertSHA256 != "" {
		fmt.Fprintf(stdout, t.LinePinnedCertSHA256Fmt+"\n", cfg.PinnedCertSHA256)
	}
	return ExitSuccess
}

func cmdConfigInit(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	t := i18n.T()
	fs := flag.NewFlagSet("config init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var configPath, url, token, pinnedCertPath, pinnedCertSHA256 string
	fs.StringVar(&configPath, "config", "", t.FlagConfigPathUsage)
	fs.StringVar(&url, "url", "", t.FlagURLUsage)
	fs.StringVar(&token, "token", "", t.FlagTokenUsage)
	fs.StringVar(&pinnedCertPath, "pinned-cert-path", "", t.FlagPinnedCertPathUsage)
	fs.StringVar(&pinnedCertSHA256, "pinned-cert-sha256", "", t.FlagPinnedCertSHA256Usage)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}

	if strings.TrimSpace(url) == "" {
		fmt.Fprintln(stderr, t.MsgURLRequired)
		return ExitGeneralError
	}

	if token == "" {
		var err error
		token, err = readTokenFromStdin(stdin, stderr)
		if err != nil {
			fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
			return ExitConfigError
		}
	}

	path := configPath
	if path == "" {
		var err error
		path, err = rommclient.DefaultConfigPath()
		if err != nil {
			fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
			return ExitConfigError
		}
	}

	cfg := &rommclient.Config{
		URL:              url,
		Token:            token,
		PinnedCertPath:   pinnedCertPath,
		PinnedCertSHA256: pinnedCertSHA256,
	}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}

	fmt.Fprintf(stdout, t.MsgWroteConfigTokenFmt+"\n", path, maskToken(cfg.Token))
	return ExitSuccess
}

func cmdConfigSetToken(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	t := i18n.T()
	fs := flag.NewFlagSet("config set-token", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var configPath, token string
	fs.StringVar(&configPath, "config", "", t.FlagConfigPathUsage)
	fs.StringVar(&token, "token", "", t.FlagTokenUsage)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}

	path, cfg, err := loadConfigOrDefault(configPath)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		fmt.Fprintln(stderr, t.HintConfigInitURLFirst)
		return ExitConfigError
	}

	if token == "" {
		token, err = readTokenFromStdin(stdin, stderr)
		if err != nil {
			fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
			return ExitConfigError
		}
	}
	cfg.Token = token

	if err := rommclient.SaveConfig(path, cfg); err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}
	fmt.Fprintf(stdout, t.MsgUpdatedTokenFmt+"\n", path, maskToken(cfg.Token))
	return ExitSuccess
}

// cmdConfigUsers dispatches "config users"'s own subcommands: a bare
// invocation (or one that starts with a flag rather than a verb) lists the
// known accounts; "refresh", "set-token", and "default" are the verbs that
// change something. Unlike cmdConfig's show/init/set-token, these don't
// need a `userset-token`-style single-word name each — multi-account
// support is additive on top of the single-account config, so its commands
// get to read more naturally as a small family of their own.
func cmdConfigUsers(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, rest := args[0], args[1:]
		switch sub {
		case "refresh":
			return cmdConfigUsersRefresh(rest, stdout, stderr, stdin)
		case "set-token":
			return cmdConfigUsersSetToken(rest, stdout, stderr, stdin)
		case "default":
			return cmdConfigUsersDefault(rest, stdout, stderr)
		default:
			fmt.Fprintf(stderr, i18n.T().MsgUnknownSubcommandFmt+"\n", "config users", sub, "refresh, set-token, default")
			return ExitGeneralError
		}
	}
	return cmdConfigUsersList(args, stdout, stderr)
}

// accountStatus renders one account's line for both the text and JSON
// listing: "fully configured" once it has a token, "doesn't have token"
// for a placeholder discovered via another account's admin-scoped
// ListUsers call. isDefault mirrors what ResolveSyncAccount("") would
// actually pick right now — an explicit ActiveUsername, or (if none is set)
// the sole usable account, since that's what sync treats as the implicit
// default without asking.
func accountStatus(cfg *rommclient.Config, a rommclient.Account) (status string, isDefault bool) {
	t := i18n.T()
	if a.HasToken() {
		status = t.StatusFullyConfigured
	} else {
		status = t.StatusNoToken
	}
	usable := cfg.UsableAccounts()
	isDefault = cfg.ActiveUsername == a.Username || (cfg.ActiveUsername == "" && len(usable) == 1 && a.HasToken())
	return status, isDefault
}

func cmdConfigUsersList(args []string, stdout, stderr io.Writer) int {
	t := i18n.T()
	fs := flag.NewFlagSet("config users", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var configPath string
	var jsonOutput bool
	fs.StringVar(&configPath, "config", "", t.FlagConfigPathUsage)
	fs.BoolVar(&jsonOutput, "json", false, t.FlagJSONUsage)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}

	path, cfg, err := loadConfigOrDefault(configPath)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		fmt.Fprintln(stderr, t.HintConfigInitCreate)
		return ExitConfigError
	}

	if jsonOutput {
		out := make([]map[string]any, 0, len(cfg.Accounts))
		for _, a := range cfg.Accounts {
			_, isDefault := accountStatus(cfg, a)
			out = append(out, map[string]any{
				"username":   a.Username,
				"has_token":  a.HasToken(),
				"is_default": isDefault,
			})
		}
		_ = writeJSON(stdout, out)
		return ExitSuccess
	}

	if len(cfg.Accounts) == 0 {
		fmt.Fprintf(stdout, t.MsgNoAccountsInPathFmt+"\n", path)
		fmt.Fprintln(stdout, t.HintConfigUsersSetToken)
		return ExitSuccess
	}

	fmt.Fprintf(stdout, t.HeaderRommAccountsAtFmt+"\n", path)
	for _, a := range cfg.Accounts {
		status, isDefault := accountStatus(cfg, a)
		if isDefault {
			status += t.SuffixDefault
		}
		fmt.Fprintf(stdout, "  %-20s (%s)\n", a.Username, status)
	}
	return ExitSuccess
}

func cmdConfigUsersRefresh(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	t := i18n.T()
	fs := flag.NewFlagSet("config users refresh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var configPath, token string
	fs.StringVar(&configPath, "config", "", t.FlagConfigPathUsage)
	fs.StringVar(&token, "token", "", t.FlagRefreshTokenUsage)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}

	path, cfg, err := loadConfigOrDefault(configPath)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		fmt.Fprintln(stderr, t.HintConfigInitFirst)
		return ExitConfigError
	}

	lookupToken := token
	if lookupToken == "" {
		if usable := cfg.UsableAccounts(); len(usable) > 0 {
			lookupToken = usable[0].Token
		} else {
			lookupToken = cfg.Token
		}
	}
	if lookupToken == "" {
		lookupToken, err = readTokenFromStdin(stdin, stderr)
		if err != nil {
			fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
			return ExitConfigError
		}
	}

	client, err := rommclient.NewClient(cfg.URL, lookupToken, cfg.PinnedCertPath, cfg.PinnedCertSHA256)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}
	ctx, cancel := context.WithTimeout(context.Background(), discoverTimeout)
	defer cancel()
	users, err := client.ListUsers(ctx)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgListUsersFailedFmt+"\n", err)
		return classifyRommError(err)
	}

	added := 0
	for _, u := range users {
		if _, ok := cfg.AccountFor(u.Username); !ok {
			added++
		}
		cfg.SetAccount(u.Username, u.ID, "")
	}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}
	fmt.Fprintf(stdout, t.MsgFetchedUsersFmt+"\n", len(users), added)
	return ExitSuccess
}

// usersVerbUsage is "usage: arksync config users <verb> <username> ..."'s
// shared error text — used by both set-token and default below.
func usersVerbUsage(stderr io.Writer, verb, extraFlags string) {
	fmt.Fprintf(stderr, i18n.T().UsageConfigUsersVerbFmt+"\n", verb, extraFlags)
}

// popUsername extracts a leading positional <username> argument before
// flag.Parse runs. Go's flag package stops parsing at the first
// non-flag token and treats everything from there on as positional
// (fs.Args()) — so a flag given *after* the username would otherwise never
// be recognized. Requiring the username first and flags after, with this
// manual pop, sidesteps that entirely.
func popUsername(args []string) (username string, rest []string, ok bool) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", args, false
	}
	return args[0], args[1:], true
}

func cmdConfigUsersSetToken(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	username, rest, ok := popUsername(args)
	if !ok {
		usersVerbUsage(stderr, "set-token", "[-token TOKEN] ")
		return ExitGeneralError
	}

	t := i18n.T()
	fs := flag.NewFlagSet("config users set-token", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var configPath, token string
	fs.StringVar(&configPath, "config", "", t.FlagConfigPathUsage)
	fs.StringVar(&token, "token", "", t.FlagSetTokenUsage)
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}
	if fs.NArg() != 0 {
		usersVerbUsage(stderr, "set-token", "[-token TOKEN] ")
		return ExitGeneralError
	}

	path, cfg, err := loadConfigOrDefault(configPath)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		fmt.Fprintln(stderr, t.HintConfigInitFirst)
		return ExitConfigError
	}
	if token == "" {
		token, err = readTokenFromStdin(stdin, stderr)
		if err != nil {
			fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
			return ExitConfigError
		}
	}

	client, err := rommclient.NewClient(cfg.URL, token, cfg.PinnedCertPath, cfg.PinnedCertSHA256)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}
	ctx, cancel := context.WithTimeout(context.Background(), discoverTimeout)
	defer cancel()
	me, err := client.CurrentUser(ctx)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgVerifyTokenFailedFmt+"\n", err)
		return classifyRommError(err)
	}
	if me.Username != username {
		fmt.Fprintf(stderr, t.MsgTokenWrongUserCLIFmt+"\n", me.Username, username)
		return ExitGeneralError
	}

	cfg.SetAccount(me.Username, me.ID, token)
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}
	fmt.Fprintf(stdout, t.MsgSavedTokenForFmt+"\n", me.Username, maskToken(token))
	return ExitSuccess
}

func cmdConfigUsersDefault(args []string, stdout, stderr io.Writer) int {
	username, rest, ok := popUsername(args)
	if !ok {
		usersVerbUsage(stderr, "default", "")
		return ExitGeneralError
	}

	t := i18n.T()
	fs := flag.NewFlagSet("config users default", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var configPath string
	fs.StringVar(&configPath, "config", "", t.FlagConfigPathUsage)
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}
	if fs.NArg() != 0 {
		usersVerbUsage(stderr, "default", "")
		return ExitGeneralError
	}

	path, cfg, err := loadConfigOrDefault(configPath)
	if err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		fmt.Fprintln(stderr, t.HintConfigInitFirst)
		return ExitConfigError
	}
	if err := cfg.SetActiveAccount(username); err != nil {
		fmt.Fprintf(stderr, t.MsgCommandErrorFmt+"\n", "config users default", err)
		return ExitGeneralError
	}
	if err := rommclient.SaveConfig(path, cfg); err != nil {
		fmt.Fprintf(stderr, t.MsgConfigErrorFmt+"\n", err)
		return ExitConfigError
	}
	fmt.Fprintf(stdout, t.MsgDefaultAccountNowFmt+"\n", username)
	return ExitSuccess
}

// classifyRommError maps a failed RomM API call to an exit code, mirroring
// sync_cmd.go's classifyEngineError: a *rommclient.APIError (wrong scope,
// unreachable server, ...) is a network/API-layer problem; anything else
// falls back to the general-error catch-all.
func classifyRommError(err error) int {
	var apiErr *rommclient.APIError
	if errors.As(err, &apiErr) {
		return ExitNetworkError
	}
	return ExitGeneralError
}

// readTokenFromStdin is the default, shell-history-safe way to give this
// CLI a token (SECURITY.md section 1's preference order: interactive prompt
// / config file / env var, never a normal-use CLI flag). It reads exactly
// one line from stdin. Note: being stdlib-only, this does not suppress
// terminal echo the way a password prompt normally would (that needs
// golang.org/x/term, a dependency this project avoids — see
// docs-work/DOC-LIN01.md) — piping the token in (e.g. from a secrets
// manager, or `pbpaste`/`xclip -o`) avoids it ever being echoed or typed at
// all, which is the recommended usage.
func readTokenFromStdin(stdin io.Reader, stderr io.Writer) (string, error) {
	t := i18n.T()
	fmt.Fprint(stderr, t.PromptEnterToken)
	scanner := bufio.NewScanner(stdin)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return "", fmt.Errorf("reading token from stdin: %w", err)
		}
		return "", errors.New(t.ErrNoTokenGiven)
	}
	token := strings.TrimSpace(scanner.Text())
	if token == "" {
		return "", errors.New(t.ErrEmptyToken)
	}
	return token, nil
}
