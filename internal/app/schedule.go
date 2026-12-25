package app

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openclaw/aicrawl/internal/sync/browser"
)

var errAgentInUse = errors.New("a LaunchAgent for another source is already there")

type launchdResult struct {
	Path                string   `json:"path"`
	Label               string   `json:"label"`
	Mode                string   `json:"mode"`
	Provider            string   `json:"provider"`
	ImportPath          string   `json:"import_path,omitempty"`
	CDPURL              string   `json:"cdp_url,omitempty"`
	ProfilePath         string   `json:"profile_path,omitempty"`
	BrowserPath         string   `json:"browser_path,omitempty"`
	RemoteDebuggingPort int      `json:"remote_debugging_port,omitempty"`
	ChatGPTAppCachePath string   `json:"chatgpt_app_cache_path,omitempty"`
	IntervalSeconds     int      `json:"interval_seconds"`
	MaxConversations    int      `json:"max_conversations,omitempty"`
	LogPath             string   `json:"log_path"`
	ProgramArguments    []string `json:"program_arguments"`
	NextSteps           []string `json:"next_steps"`

	Environment map[string]string `json:"environment,omitempty"`
}

// launchdCommand is what every agent of one command has in common.
type launchdCommand struct {
	rt          runtime
	args        []string
	environment map[string]string
}

type launchdBatchResult struct {
	Mode            string                 `json:"mode"`
	IntervalSeconds int                    `json:"interval_seconds"`
	Results         []launchdResult        `json:"results"`
	Skipped         []launchdSkippedResult `json:"skipped,omitempty"`
	NextSteps       []string               `json:"next_steps"`
}

type launchdSkippedResult struct {
	Provider   string `json:"provider"`
	ImportPath string `json:"import_path"`
	Label      string `json:"label"`
	Reason     string `json:"reason"`
}

type localDefaultImportRoot struct {
	Provider string
	Path     string
	Label    string
}

func (a *App) schedule(ctx context.Context, globals globalOptions, args []string) error {
	if len(args) == 0 || args[0] != "launchd" {
		return withExitCode(2, fmt.Errorf("schedule requires subcommand launchd"))
	}
	return a.scheduleLaunchd(ctx, globals, args[1:])
}

func (a *App) scheduleLaunchd(ctx context.Context, globals globalOptions, args []string) error {
	parsed, err := parseOptions(args, boolSet("json", "local-defaults", "force"), valueSet("provider", "import-path", "cdp-url", "profile", "browser", "remote-debugging-port", "chatgpt-app-cache", "interval-minutes", "max-conversations", "out", "aicrawl-bin", "label"))
	if err != nil {
		return withExitCode(2, err)
	}
	if len(parsed.positionals) != 0 {
		return withExitCode(2, fmt.Errorf("schedule launchd does not accept positional arguments"))
	}
	if parsed.bools["local-defaults"] {
		return a.scheduleLaunchdLocalDefaults(ctx, globals, parsed)
	}
	if strings.TrimSpace(parsed.values["import-path"]) != "" {
		return a.scheduleLaunchdImport(ctx, globals, parsed)
	}
	return a.scheduleLaunchdWeb(ctx, globals, parsed)
}

// resolveLaunchdCommand keeps the config, archive and program of this shell. launchd starts agents in
// the root folder, with a short PATH and without the variables of the shell.
func resolveLaunchdCommand(globals globalOptions, parsed parsedOptions) (launchdCommand, error) {
	program := strings.TrimSpace(parsed.values["aicrawl-bin"])
	if program == "" {
		executable, err := os.Executable()
		if err != nil {
			return launchdCommand{}, fmt.Errorf("find the aicrawl program, or pass --aicrawl-bin: %w", err)
		}
		program = executable
	}
	program, err := programPath(program)
	if err != nil {
		return launchdCommand{}, withExitCode(2, fmt.Errorf("--aicrawl-bin: %w", err))
	}
	rt, err := archiveRuntime(globals.configPath, true)
	if err != nil {
		return launchdCommand{}, err
	}
	command := launchdCommand{rt: rt, args: []string{program}, environment: map[string]string{}}
	if globals.configPath != "" || strings.TrimSpace(os.Getenv(configEnv)) != "" {
		configPath, err := absolutePath(rt.ConfigPath)
		if err != nil {
			return launchdCommand{}, err
		}
		command.args = append(command.args, "--config", configPath)
	}
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		if value := strings.TrimSpace(os.Getenv(name)); filepath.IsAbs(value) {
			command.environment[name] = value
		}
	}
	return command, nil
}

// agent completes result for the given aicrawl arguments.
func (c launchdCommand) agent(result launchdResult, args ...string) (launchdResult, error) {
	logPath, err := absolutePath(filepath.Join(c.rt.LogDir, result.Label+".log"))
	if err != nil {
		return launchdResult{}, err
	}
	result.LogPath = logPath
	result.Environment = c.environment
	result.ProgramArguments = append(slices.Clone(c.args), args...)
	return result, nil
}

func absolutePath(path string) (string, error) {
	return filepath.Abs(expandPath(path))
}

// programPath returns the full path of a program that is given by path or by name.
func programPath(program string) (string, error) {
	if !strings.ContainsRune(program, os.PathSeparator) {
		found, err := exec.LookPath(program)
		if err != nil {
			return "", err
		}
		program = found
	}
	return absolutePath(program)
}

func (a *App) scheduleLaunchdLocalDefaults(ctx context.Context, globals globalOptions, parsed parsedOptions) error {
	if parsed.values["provider"] != "" || parsed.values["import-path"] != "" || parsed.values["cdp-url"] != "" || parsed.values["profile"] != "" || parsed.values["browser"] != "" || parsed.values["remote-debugging-port"] != "" || parsed.values["chatgpt-app-cache"] != "" || parsed.values["max-conversations"] != "" || parsed.values["out"] != "" || parsed.values["label"] != "" {
		return withExitCode(2, fmt.Errorf("--local-defaults cannot be combined with provider, import-path, web-sync, --out, or --label options"))
	}
	intervalMinutes, err := parsePositiveOption("interval-minutes", parsed.values["interval-minutes"], 15)
	if err != nil {
		return withExitCode(2, err)
	}
	command, err := resolveLaunchdCommand(globals, parsed)
	if err != nil {
		return err
	}
	intervalSeconds := intervalMinutes * 60
	result := launchdBatchResult{
		Mode:            "local_defaults",
		IntervalSeconds: intervalSeconds,
		Results:         []launchdResult{},
		NextSteps: []string{
			"Load the generated LaunchAgents with launchctl when you are ready.",
			"Only roots that existed when this command ran were scheduled.",
			"Run `aicrawl status --json` to see local_sources freshness after the agents run.",
		},
	}
	for _, root := range defaultLocalImportRoots() {
		info, err := os.Stat(root.Path)
		switch {
		case err == nil && info.IsDir():
			item, err := buildLaunchdImportResult(command, root.Provider, root.Path, root.Label, defaultLaunchAgentPath(root.Label), intervalSeconds)
			if err != nil {
				return err
			}
			err = writeLaunchAgent(item, parsed.bools["force"])
			if errors.Is(err, errAgentInUse) {
				result.Skipped = append(result.Skipped, launchdSkippedResult{Provider: root.Provider, ImportPath: root.Path, Label: root.Label, Reason: "label_in_use"})
				continue
			}
			if err != nil {
				return err
			}
			result.Results = append(result.Results, item)
		case err == nil:
			result.Skipped = append(result.Skipped, launchdSkippedResult{Provider: root.Provider, ImportPath: root.Path, Label: root.Label, Reason: "not_directory"})
		case errors.Is(err, os.ErrNotExist):
			result.Skipped = append(result.Skipped, launchdSkippedResult{Provider: root.Provider, ImportPath: root.Path, Label: root.Label, Reason: "missing"})
		default:
			result.Skipped = append(result.Skipped, launchdSkippedResult{Provider: root.Provider, ImportPath: root.Path, Label: root.Label, Reason: "unreadable"})
		}
	}
	_ = ctx
	if globals.format == "json" || parsed.bools["json"] {
		return writeJSON(a.stdout, result)
	}
	if err := writeTextLine(a.stdout, "wrote %d LaunchAgents, skipped %d missing or unavailable roots", len(result.Results), len(result.Skipped)); err != nil {
		return err
	}
	for _, skipped := range result.Skipped {
		if skipped.Reason == "label_in_use" {
			if err := writeTextLine(a.stdout, "kept %s, which reads another source; pass --force to replace it", skipped.Label); err != nil {
				return err
			}
		}
	}
	return writeTextLine(a.stdout, "load generated agents with launchctl when you are ready")
}

func (a *App) scheduleLaunchdImport(ctx context.Context, globals globalOptions, parsed parsedOptions) error {
	if parsed.values["cdp-url"] != "" || parsed.values["profile"] != "" || parsed.values["browser"] != "" || parsed.values["remote-debugging-port"] != "" || parsed.values["chatgpt-app-cache"] != "" || parsed.values["max-conversations"] != "" {
		return withExitCode(2, fmt.Errorf("--import-path cannot be combined with web-sync options"))
	}
	provider, err := importProvider(parsed.values["provider"])
	if err != nil {
		return withExitCode(2, err)
	}
	if provider == "auto" {
		return withExitCode(2, fmt.Errorf("--provider is required with --import-path and cannot be auto"))
	}
	importPath, err := absolutePath(parsed.values["import-path"])
	if err != nil {
		return err
	}
	intervalMinutes, err := parsePositiveOption("interval-minutes", parsed.values["interval-minutes"], 15)
	if err != nil {
		return withExitCode(2, err)
	}
	label := strings.TrimSpace(parsed.values["label"])
	if label == "" {
		label = "com.openclaw.aicrawl.import." + provider
	}
	outPath, err := scheduleOutputPath(parsed, label)
	if err != nil {
		return err
	}
	command, err := resolveLaunchdCommand(globals, parsed)
	if err != nil {
		return err
	}
	result, err := buildLaunchdImportResult(command, provider, importPath, label, outPath, intervalMinutes*60)
	if err != nil {
		return err
	}
	if err := writeLaunchAgent(result, parsed.bools["force"]); err != nil {
		return err
	}
	_ = ctx
	if globals.format == "json" || parsed.bools["json"] {
		return writeJSON(a.stdout, result)
	}
	if err := writeTextLine(a.stdout, "wrote LaunchAgent to %s", outPath); err != nil {
		return err
	}
	return writeTextLine(a.stdout, "load with: launchctl bootstrap gui/$(id -u) %s", outPath)
}

func buildLaunchdImportResult(command launchdCommand, provider, importPath, label, outPath string, intervalSeconds int) (launchdResult, error) {
	return command.agent(launchdResult{
		Path:            outPath,
		Label:           label,
		Mode:            "import",
		Provider:        provider,
		ImportPath:      importPath,
		IntervalSeconds: intervalSeconds,
		NextSteps:       []string{"Load the LaunchAgent with launchctl when you are ready.", "Recurring imports are idempotent by source kind, provider, and source hash."},
	}, "import", importPath, "--provider", provider, "--json")
}

func (a *App) scheduleLaunchdWeb(ctx context.Context, globals globalOptions, parsed parsedOptions) error {
	provider, err := webProvider(parsed.values["provider"])
	if err != nil {
		return withExitCode(2, err)
	}
	chatGPTAppCachePath := strings.TrimSpace(parsed.values["chatgpt-app-cache"])
	if chatGPTAppCachePath != "" {
		if provider != "chatgpt" {
			return withExitCode(2, fmt.Errorf("--chatgpt-app-cache is only supported with --provider chatgpt"))
		}
		chatGPTAppCachePath, err = absolutePath(chatGPTAppCachePath)
		if err != nil {
			return err
		}
	}
	cdpURL := strings.TrimSpace(parsed.values["cdp-url"])
	if cdpURL != "" {
		if err := browser.ValidateCDPURL(cdpURL); err != nil {
			return withExitCode(2, err)
		}
	}
	intervalMinutes, err := parsePositiveOption("interval-minutes", parsed.values["interval-minutes"], 15)
	if err != nil {
		return withExitCode(2, err)
	}
	maxConversations, err := parsePositiveOption("max-conversations", parsed.values["max-conversations"], 50)
	if err != nil {
		return withExitCode(2, err)
	}
	remoteDebuggingPort, hasRemoteDebuggingPort, err := parseNonNegativeOption("remote-debugging-port", parsed.values["remote-debugging-port"])
	if err != nil {
		return withExitCode(2, err)
	}
	browserPath := strings.TrimSpace(parsed.values["browser"])
	if browserPath == "" && cdpURL == "" {
		browserPath = strings.TrimSpace(os.Getenv("AICRAWL_BROWSER"))
	}
	if browserPath != "" {
		browserPath, err = programPath(browserPath)
		if err != nil {
			return withExitCode(2, fmt.Errorf("--browser: %w", err))
		}
	}
	command, err := resolveLaunchdCommand(globals, parsed)
	if err != nil {
		return err
	}
	profilePath := strings.TrimSpace(parsed.values["profile"])
	if cdpURL == "" && profilePath == "" {
		profilePath = filepath.Join(command.rt.CacheDir, "browser-profiles", provider)
	}
	if profilePath != "" {
		profilePath, err = absolutePath(profilePath)
		if err != nil {
			return err
		}
	}
	label := strings.TrimSpace(parsed.values["label"])
	if label == "" {
		label = "com.openclaw.aicrawl.sync." + provider
	}
	outPath, err := scheduleOutputPath(parsed, label)
	if err != nil {
		return err
	}
	programArgs := []string{
		"sync", "web",
		"--provider", provider,
		"--max-conversations", fmt.Sprint(maxConversations),
		"--json",
	}
	if cdpURL != "" {
		programArgs = append(programArgs, "--cdp-url", cdpURL)
	} else {
		programArgs = append(programArgs, "--profile", profilePath)
		if browserPath != "" {
			programArgs = append(programArgs, "--browser", browserPath)
		}
		if hasRemoteDebuggingPort {
			programArgs = append(programArgs, "--remote-debugging-port", fmt.Sprint(remoteDebuggingPort))
		}
	}
	if chatGPTAppCachePath != "" {
		programArgs = append(programArgs, "--chatgpt-app-cache", chatGPTAppCachePath)
	}
	nextSteps := []string{"Load the LaunchAgent with launchctl when you are ready."}
	if cdpURL != "" {
		nextSteps = append([]string{"Keep the browser running with remote debugging enabled at the configured CDP URL."}, nextSteps...)
	} else {
		nextSteps = append([]string{
			"The first run may launch the dedicated browser profile; log in normally if the provider asks.",
			"Future runs reuse the same profile and keep authentication inside browser storage.",
		}, nextSteps...)
	}
	result, err := command.agent(launchdResult{
		Path:                outPath,
		Label:               label,
		Mode:                "sync_web",
		Provider:            provider,
		CDPURL:              cdpURL,
		ProfilePath:         profilePath,
		BrowserPath:         browserPath,
		RemoteDebuggingPort: remoteDebuggingPort,
		ChatGPTAppCachePath: chatGPTAppCachePath,
		IntervalSeconds:     intervalMinutes * 60,
		MaxConversations:    maxConversations,
		NextSteps:           nextSteps,
	}, programArgs...)
	if err != nil {
		return err
	}
	if err := writeLaunchAgent(result, parsed.bools["force"]); err != nil {
		return err
	}
	_ = ctx
	if globals.format == "json" || parsed.bools["json"] {
		return writeJSON(a.stdout, result)
	}
	if err := writeTextLine(a.stdout, "wrote LaunchAgent to %s", outPath); err != nil {
		return err
	}
	return writeTextLine(a.stdout, "load with: launchctl bootstrap gui/$(id -u) %s", outPath)
}

func scheduleOutputPath(parsed parsedOptions, label string) (string, error) {
	outPath := strings.TrimSpace(parsed.values["out"])
	if outPath == "" {
		return defaultLaunchAgentPath(label), nil
	}
	return absolutePath(outPath)
}

func defaultLocalImportRoots() []localDefaultImportRoot {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "~"
	}
	return []localDefaultImportRoot{
		{
			Provider: "openclaw",
			Path:     filepath.Join(home, ".openclaw", "agents", "main", "sessions"),
			Label:    "com.openclaw.aicrawl.import.openclaw",
		},
		{
			Provider: "codex",
			Path:     filepath.Join(home, ".codex", "sessions"),
			Label:    "com.openclaw.aicrawl.import.codex",
		},
		{
			Provider: "gemini",
			Path:     filepath.Join(home, ".gemini"),
			Label:    "com.openclaw.aicrawl.import.gemini",
		},
		{
			Provider: "claude-code",
			Path:     filepath.Join(home, ".claude", "projects"),
			Label:    "com.openclaw.aicrawl.import.claude-code-cli",
		},
		{
			Provider: "claude-code",
			Path:     filepath.Join(home, "Library", "Application Support", "Claude"),
			Label:    "com.openclaw.aicrawl.import.claude-desktop",
		},
		{
			Provider: "cursor",
			Path:     filepath.Join(home, "Library", "Application Support", "Cursor"),
			Label:    "com.openclaw.aicrawl.import.cursor",
		},
		{
			Provider: "hermes",
			Path:     filepath.Join(home, ".hermes"),
			Label:    "com.openclaw.aicrawl.import.hermes",
		},
	}
}

func defaultLaunchAgentPath(label string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "~"
	}
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

// writeLaunchAgent replaces an agent that reads another source only with force.
func writeLaunchAgent(agent launchdResult, force bool) error {
	existing, err := os.ReadFile(agent.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read LaunchAgent: %w", err)
	}
	if err == nil && !force && launchdSource(launchdProgramArguments(existing)) != launchdSource(agent.ProgramArguments) {
		return fmt.Errorf("%w: %s. Pass another --label to add an agent, or --force to replace this one", errAgentInUse, agent.Path)
	}
	if err := os.MkdirAll(filepath.Dir(agent.Path), 0o700); err != nil {
		return fmt.Errorf("create LaunchAgent directory: %w", err)
	}
	if err := createPrivateLog(agent.LogPath); err != nil {
		return err
	}
	if err := os.WriteFile(agent.Path, []byte(renderLaunchAgent(agent)), 0o600); err != nil {
		return fmt.Errorf("write LaunchAgent: %w", err)
	}
	return nil
}

// createPrivateLog creates the log file, because launchd would let every user read it.
func createPrivateLog(path string) error {
	if err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("create agent log: %w", err)
	}
	if err := errors.Join(file.Chmod(0o600), file.Close()); err != nil {
		return fmt.Errorf("create agent log: %w", err)
	}
	return nil
}

// launchdSource names what an agent reads.
func launchdSource(args []string) string {
	if len(args) > 2 && args[1] == "--config" {
		args = args[2:]
	}
	if len(args) < 3 {
		return ""
	}
	source := []string{args[1], argumentValue(args, "--provider")}
	if args[1] == "import" {
		source = append(source, args[2])
	} else {
		source = append(source, argumentValue(args, "--profile"), argumentValue(args, "--cdp-url"))
	}
	return strings.Join(source, "\n")
}

func argumentValue(args []string, option string) string {
	if i := slices.Index(args, option); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

// launchdProgramArguments reads the command from an agent. It returns nil if there is none.
func launchdProgramArguments(plist []byte) []string {
	var agent struct {
		Dict struct {
			Items []struct {
				XMLName xml.Name
				Text    string   `xml:",chardata"`
				Strings []string `xml:"string"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if err := xml.NewDecoder(bytes.NewReader(plist)).Decode(&agent); err != nil {
		return nil
	}
	items := agent.Dict.Items
	for i := range items {
		if items[i].XMLName.Local == "key" && items[i].Text == "ProgramArguments" && i+1 < len(items) {
			return items[i+1].Strings
		}
	}
	return nil
}

func renderLaunchAgent(agent launchdResult) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "https://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	b.WriteString("<dict>\n")
	writePlistKeyString(&b, "Label", agent.Label)
	b.WriteString("  <key>ProgramArguments</key>\n")
	b.WriteString("  <array>\n")
	for _, arg := range agent.ProgramArguments {
		b.WriteString("    <string>")
		_ = xml.EscapeText(&b, []byte(arg))
		b.WriteString("</string>\n")
	}
	b.WriteString("  </array>\n")
	if len(agent.Environment) > 0 {
		b.WriteString("  <key>EnvironmentVariables</key>\n")
		b.WriteString("  <dict>\n")
		for _, name := range slices.Sorted(maps.Keys(agent.Environment)) {
			writePlistKeyString(&b, name, agent.Environment[name])
		}
		b.WriteString("  </dict>\n")
	}
	writePlistKeyInteger(&b, "StartInterval", agent.IntervalSeconds)
	writePlistKeyBool(&b, "RunAtLoad", true)
	if argumentValue(agent.ProgramArguments, "--profile") != "" {
		// The sync starts a browser. Without this, launchd kills it when the sync ends, also while
		// the user is logging in.
		writePlistKeyBool(&b, "AbandonProcessGroup", true)
	}
	writePlistKeyString(&b, "StandardErrorPath", agent.LogPath)
	b.WriteString("</dict>\n")
	b.WriteString("</plist>\n")
	return b.String()
}

func writePlistKeyString(b *strings.Builder, key, value string) {
	b.WriteString("  <key>")
	_ = xml.EscapeText(b, []byte(key))
	b.WriteString("</key>\n")
	b.WriteString("  <string>")
	_ = xml.EscapeText(b, []byte(value))
	b.WriteString("</string>\n")
}

func writePlistKeyInteger(b *strings.Builder, key string, value int) {
	b.WriteString("  <key>")
	_ = xml.EscapeText(b, []byte(key))
	b.WriteString("</key>\n")
	b.WriteString("  <integer>")
	b.WriteString(fmt.Sprint(value))
	b.WriteString("</integer>\n")
}

func writePlistKeyBool(b *strings.Builder, key string, value bool) {
	b.WriteString("  <key>")
	_ = xml.EscapeText(b, []byte(key))
	b.WriteString("</key>\n")
	if value {
		b.WriteString("  <true/>\n")
	} else {
		b.WriteString("  <false/>\n")
	}
}
