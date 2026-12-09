package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// Agent is a CLI that deckhand can run in a session.
type Agent struct {
	Name string // shown in the UI and stored with the session

	// Either a program...
	Exe  string   // on PATH, or a path to an .exe, .cmd or .bat
	Args []string // extra arguments

	// ...or a PowerShell command, run with your profile loaded (so functions
	// and aliases from it work).
	Pwsh   string
	Resume string // PowerShell command to resume a Claude session; {id} is the session ID

	Claude bool // it runs Claude Code: status comes from hooks, sessions can be resumed
	Custom bool // defined in the config file
}

// CanResume reports whether a stopped session can continue its conversation.
func (a Agent) CanResume() bool {
	return a.Claude && (a.Pwsh == "" || a.Resume != "")
}

var builtinAgents = []Agent{
	{Name: "claude", Exe: "claude", Claude: true},
	{Name: "codex", Exe: "codex"},
	{Name: "gemini", Exe: "gemini"},
	{Name: "pwsh", Exe: "pwsh", Args: []string{"-NoLogo"}},
	{Name: "powershell", Exe: "powershell", Args: []string{"-NoLogo"}},
	{Name: "cmd", Exe: "cmd"},
}

// allAgents is the built-in agents plus those from the config file.
var allAgents = builtinAgents

func agentByName(name string) (Agent, bool) {
	for _, a := range allAgents {
		if a.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}

// availableAgents returns the agents that can run on this machine: custom
// agents first, then built-ins found on PATH (Windows PowerShell is dropped
// when PowerShell 7 is present).
func availableAgents() []Agent {
	var out []Agent
	havePwsh := false
	for _, a := range allAgents {
		if a.Pwsh != "" {
			if pwshPath() == "" {
				continue
			}
		} else if _, err := exec.LookPath(a.Exe); err != nil {
			continue
		}
		if a.Name == "pwsh" {
			havePwsh = true
		}
		if a.Name == "powershell" && havePwsh {
			continue
		}
		out = append(out, a)
	}
	return out
}

// pwshPath finds PowerShell 7, falling back to Windows PowerShell.
func pwshPath() string {
	for _, name := range []string{"pwsh", "powershell"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// Config file -----------------------------------------------------------------

type config struct {
	Agents []agentConfig `toml:"agents"`
}

type agentConfig struct {
	Name    string   `toml:"name"`
	Command string   `toml:"command,omitempty"`
	Args    []string `toml:"args,omitempty"`
	Pwsh    string   `toml:"pwsh,omitempty"`
	Type    string   `toml:"type,omitempty"`
	Resume  string   `toml:"resume,omitempty"`
}

// configPath is ~/.config/deckhand/config.toml (DECKHAND_CONFIG overrides).
func configPath() string {
	if p := os.Getenv("DECKHAND_CONFIG"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(dataDir(), "config.toml")
	}
	return filepath.Join(home, ".config", "deckhand", "config.toml")
}

// loadAgents returns the built-in agents plus those in the config file. A
// custom agent with a built-in's name replaces it. On error the built-ins
// are still returned.
func loadAgents() ([]Agent, error) {
	data, err := os.ReadFile(configPath())
	if errors.Is(err, os.ErrNotExist) {
		return builtinAgents, nil
	}
	if err != nil {
		return builtinAgents, err
	}
	return parseAgents(string(data))
}

func parseAgents(text string) ([]Agent, error) {
	var cfg config
	if _, err := toml.Decode(text, &cfg); err != nil {
		return builtinAgents, fmt.Errorf("%s: %w", configPath(), err)
	}
	var custom []Agent
	seen := map[string]bool{}
	for i, c := range cfg.Agents {
		a, err := c.toAgent()
		if err != nil {
			return builtinAgents, fmt.Errorf("%s: agent %d: %w", configPath(), i+1, err)
		}
		if seen[a.Name] {
			return builtinAgents, fmt.Errorf("%s: agent %q is defined twice", configPath(), a.Name)
		}
		seen[a.Name] = true
		custom = append(custom, a)
	}
	out := custom
	for _, b := range builtinAgents {
		if !seen[b.Name] {
			out = append(out, b)
		}
	}
	return out, nil
}

func (c agentConfig) toAgent() (Agent, error) {
	a := Agent{Name: strings.TrimSpace(c.Name), Custom: true}
	if a.Name == "" {
		return a, errors.New("missing name")
	}
	switch c.Type {
	case "", "other":
	case "claude":
		a.Claude = true
	default:
		return a, fmt.Errorf("type must be \"claude\" or left out, not %q", c.Type)
	}
	switch {
	case c.Pwsh != "" && c.Command != "":
		return a, errors.New(`set either "command" or "pwsh", not both`)
	case c.Pwsh != "":
		a.Pwsh = c.Pwsh
	case c.Command != "":
		if strings.EqualFold(filepath.Ext(c.Command), ".ps1") {
			// Run scripts inside PowerShell so the claude shim applies.
			a.Pwsh = "& " + psQuote(c.Command)
			for _, arg := range c.Args {
				a.Pwsh += " " + psQuote(arg)
			}
		} else {
			a.Exe, a.Args = c.Command, c.Args
		}
	default:
		return a, errors.New(`set "command" or "pwsh"`)
	}
	if c.Resume != "" {
		if a.Pwsh == "" {
			return a, errors.New(`"resume" only applies to "pwsh" agents (a "command" agent with type "claude" resumes with --resume)`)
		}
		if !strings.Contains(c.Resume, "{id}") {
			return a, errors.New(`"resume" must contain {id}`)
		}
		a.Resume = c.Resume
	}
	return a, nil
}

// psQuote quotes a string for PowerShell.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

const sampleConfig = `# deckhand agents: each [[agents]] entry shows up in the new-session dialog,
# before the built-in ones (claude, codex, gemini, pwsh, cmd).
# To change these settings without editing this file, press c in deckhand.
#
# A PowerShell command, function or alias from your profile:
#
# [[agents]]
# name   = "smc"                # shown in the agent row
# pwsh   = "smc"                # run in PowerShell with your profile loaded
# type   = "claude"             # it starts Claude: status from hooks, resumable
# resume = "smc -Resume {id}"   # how to resume (and fork, f); {id} is the Claude session ID
#
# For type = "claude", deckhand defines a PowerShell function named "claude"
# for that session. Your command calls it instead of claude.exe, and it adds
# the hook settings, so neither your script nor ~/.claude/settings.json needs
# to change.
#
# A program (on PATH or a full path), .cmd/.bat, or .ps1 script:
#
# [[agents]]
# name    = "claude-opus"
# command = "claude"
# args    = ["--model", "opus"]
# type    = "claude"

# Desktop notifications when a session needs you or a Claude session
# finishes its turn. "unfocused" (the default) only notifies while
# deckhand's window isn't focused; "always" notifies every time.
#
# [notifications]
# enabled = true
# when    = "unfocused"

# What o (editor) and t (terminal) run for the selected session's folder.
# {dir} is the folder. The command is split into words first, then {dir}
# is filled in, so a folder name can't add arguments. No shell is used.
# Without an editor, o uses VS Code (code) if it's on PATH, else Explorer.
# multi is what o and t do for a session with more than one folder (a
# code repo or worktree beside the start folder, or folders added with
# /add-dir): "ask" (the default) shows a picker with "All folders" first,
# "all" opens every folder (one VS Code workspace, or one terminal tab
# each) and "first" opens the same folder as before: the worktree if
# there is one, otherwise the start folder.
#
# [open]
# editor   = 'rider64.exe "{dir}"'
# terminal = 'wt.exe -w 0 nt -d "{dir}"'
# multi    = "ask"

# The session list. toggle_key hides and shows it from anywhere (inside a
# session too, so that key no longer reaches the agent). back_key goes back
# to the list from inside a session; ctrl+q and ctrl+] always do too. While
# it's hidden, status_line shows how many sessions need you at the end of
# the header row. follow_claude_title names Claude sessions after Claude's
# title for the conversation: its automatic title, then /rename. r still
# renames a session, and the latest rename wins. false keeps the name a
# session was given.
#
# [list]
# toggle_key          = "f3"  # the default; or "f2", 'ctrl+\', ...
# back_key            = "f5"  # the default; or "f10", ...
# status_line         = true
# follow_claude_title = true

# The scratch pad: notes for each session in a pane below its terminal (e in
# the list). key opens it from inside a session, or moves to it, and closes
# it from the pad; it can't be a [list] key or F1. Gemini CLI uses F6, so
# pick another key if you run it. height is the pad's share of the rows
# (0.33) or a number of lines (12). copy_on_select copies a mouse selection
# in the pad to the clipboard when the drag ends, or on a double click, as
# terminals do; a keyboard selection always waits for ctrl+c.
#
# [pad]
# key            = "f6"       # the default; or "f7", ...
# height         = 0.33
# copy_on_select = true

# Each session's output (scrollback and screen) is saved to
# %LOCALAPPDATA%\deckhand\sessions\<id>\screen.ans, so an exited session
# still shows it after deckhand restarts. It can include anything printed on
# screen, secrets too. save = false stops saving it.
#
# [history]
# save  = true
# lines = 5000                # lines kept per session, at most 5000

# What each Claude session has cost, on its third line in the list, and
# today's total in the list header. "dollars" (the default) is at API
# prices; on a Pro or Max plan that's notional. "tokens" shows tokens
# instead, "off" hides it. statusline = false stops deckhand adding its
# status line recorder to Claude sessions (it runs your own status line
# too); then only the transcript estimate (~$) is shown. [cost.prices]
# overrides the built-in prices, in dollars per million tokens.
#
# [cost]
# show       = "dollars"      # or "tokens", "off"
# statusline = true
#
# [cost.prices]
# "claude-opus-5-5" = { input = 4, output = 20, cache_read = 0.2 }

# How full each Claude session's context window is, on its third line:
# "meter" (the default, "▰▰▰▱▱ 57%"), "percent" or "tokens"
# ("114k/200k"). The window size comes from Claude's status line, else
# [info.context_windows] for the model, else the model ID ("[1m]" and
# 1M-context models), else context_window, else 200000.
#
# [info]
# context        = "meter"
# context_window = 200000
#
# [info.context_windows]
# "claude-opus-4-6" = 1000000

# The session header above the terminal shows Claude's latest reply before
# the folder. reply_width caps it to a share of the header's width, in
# percent (default 40), so a long reply can't push the folder out of view.
# 0 hides the reply in the header; the session list still shows it.
#
# [header]
# reply_width = 40

# C in the list gives the selected session or group a color: a bar at the
# left of its rows, and its name in the header. These change what the
# palette's names look like (red, orange, yellow, green, teal, blue, purple,
# pink, gray). They can't add names: any other color can be typed as hex in
# the picker.
#
# [colors]
# red  = "#e06c75"
# blue = "#61afef"

# Paths show the home folder as ~. An alias also hides a folder behind a
# short name, for demos and screen sharing: with this one,
# C:\src\notes\features\x shows as notes\features\x. Matching ignores case
# and works at folder boundaries; the longest prefix wins. It's display
# only: stored paths and the commands deckhand runs don't change. The
# new-session dialog also lists the aliases as places to start from.
#
# [[paths.alias]]
# prefix = 'C:\src\notes'
# name   = "notes"

# A word or two in the new-session dialog's folder box ("shop ui") jumps
# to a folder anywhere: recent folders, zoxide's (when zoxide is on PATH)
# and the folders under these roots, scanned in the background to
# roots_depth levels (1 to 6). zoxide = false leaves zoxide out.
#
# [paths]
# roots       = ['C:\src', '~\work']
# roots_depth = 2
# zoxide      = true

# Worktree sessions (the Worktree row in the new-session dialog, or W in
# the list): each gets its own git worktree and branch. root is where the
# worktrees go; {repo} is the repo's main checkout, and a relative root is
# next to the repo. base is the branch to start from (default: the repo's
# default branch). setup runs in each new worktree before the agent starts.
#
# [worktree]
# root  = "{repo}-wt"
# base  = ""
# setup = "npm ci"
`

// runConfig implements "deckhand config": print the config path, creating
// a commented sample if there's no file yet.
func runConfig() int {
	p := configPath()
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
			_ = os.WriteFile(p, []byte(sampleConfig), 0o644)
		}
	}
	fmt.Println(p)
	if _, err := loadAgents(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

// The claude shim -------------------------------------------------------------

const claudeShim = `# Written by deckhand. For one session, a "claude" function wraps claude.exe
# and adds deckhand's hook settings (and a worktree session's folder and
# instructions), so they apply even when Claude is started by your own
# PowerShell function or script.
function global:claude {
    $exe = Get-Command -Name claude -CommandType Application -ErrorAction Stop | Select-Object -First 1
    $extra = @()
    # --add-dir takes several folders, so a flag with a value must follow it.
    if ($env:DECKHAND_CLAUDE_ADD_DIR) { $extra += '--add-dir', $env:DECKHAND_CLAUDE_ADD_DIR }
    if ($env:DECKHAND_CLAUDE_PROMPT) { $extra += '--append-system-prompt', $env:DECKHAND_CLAUDE_PROMPT }
    if ($env:DECKHAND_CLAUDE_SETTINGS) { $extra += '--settings', $env:DECKHAND_CLAUDE_SETTINGS }
    $resuming = $false
    $forking = $false
    foreach ($a in $args) {
        if ($a -in '--resume', '-r', '--continue', '-c') { $resuming = $true }
        if ($a -eq '--fork-session') { $forking = $true }
    }
    # A fork (f in deckhand) resumes a copy of the conversation into a new
    # session ID, which Claude accepts with --session-id only together with
    # --fork-session.
    if ($env:DECKHAND_CLAUDE_FORK -eq '1' -and $resuming -and -not $forking) {
        $extra += '--fork-session'
        $forking = $true
    }
    if ($env:DECKHAND_CLAUDE_SESSION_ID -and (-not $resuming -or $forking)) {
        $extra += '--session-id', $env:DECKHAND_CLAUDE_SESSION_ID
    }
    & $exe.Source @extra @args
}
`

func writeClaudeShim() (string, error) {
	if err := os.MkdirAll(dataDir(), 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dataDir(), "claude-shim.ps1")
	return p, os.WriteFile(p, []byte(claudeShim), 0o600)
}

// launchSpec is what to run for a session.
type launchSpec struct {
	exe  string
	args []string
	env  []string
}

// launchExtras is what a session adds to its agent's command line: for a
// worktree outside the start folder, the folder Claude may use and the
// instructions about it, and the environment for every agent.
type launchExtras struct {
	addDir string   // claude --add-dir
	prompt string   // claude --append-system-prompt
	env    []string // DECKHAND_WORKTREE=..., DECKHAND_BRANCH=...
	dir    string   // the folder the agent starts in

	// forkFrom is the Claude session ID a fork (f) copies its conversation
	// from. The new conversation gets claudeID.
	forkFrom string
}

var errForkNeedsResume = errors.New(`forking needs the agent's "resume" command`)

// buildLaunch works out the command line for an agent. claudeID is the
// Claude session ID to create (or resume, when resume is true). With
// extra.forkFrom set, a Claude agent resumes that conversation into a new
// one with the ID claudeID (claude --resume <from> --fork-session
// --session-id <claudeID>).
func buildLaunch(a Agent, sessionID, claudeID string, resume bool, extra launchExtras) (launchSpec, error) {
	spec := launchSpec{env: append([]string{}, extra.env...)}
	fork := a.Claude && extra.forkFrom != ""
	if fork {
		resume = false
		if a.Pwsh != "" && a.Resume == "" {
			return spec, errForkNeedsResume
		}
	}
	var settings string
	if a.Claude {
		var err error
		if settings, err = writeClaudeSettings(sessionID, extra.dir); err != nil {
			return spec, fmt.Errorf("write hook settings: %w", err)
		}
	}

	if a.Pwsh != "" {
		shell := pwshPath()
		if shell == "" {
			return spec, errors.New("PowerShell not found")
		}
		script := a.Pwsh
		switch {
		case fork:
			// The shim adds --fork-session and the new --session-id.
			script = strings.ReplaceAll(a.Resume, "{id}", extra.forkFrom)
		case resume:
			script = strings.ReplaceAll(a.Resume, "{id}", claudeID)
		}
		if a.Claude {
			shim, err := writeClaudeShim()
			if err != nil {
				return spec, fmt.Errorf("write claude shim: %w", err)
			}
			spec.env = append(spec.env, "DECKHAND_SHIM="+shim, "DECKHAND_CLAUDE_SETTINGS="+settings)
			if extra.addDir != "" {
				spec.env = append(spec.env, "DECKHAND_CLAUDE_ADD_DIR="+extra.addDir)
			}
			if extra.prompt != "" {
				spec.env = append(spec.env, "DECKHAND_CLAUDE_PROMPT="+extra.prompt)
			}
			if !resume {
				spec.env = append(spec.env, "DECKHAND_CLAUDE_SESSION_ID="+claudeID)
			}
			if fork {
				spec.env = append(spec.env, "DECKHAND_CLAUDE_FORK=1")
			}
			script = ". $env:DECKHAND_SHIM; " + script
		}
		spec.exe = shell
		spec.args = []string{"-NoLogo", "-Command", script + "; exit $LASTEXITCODE"}
		return spec, nil
	}

	exe, err := exec.LookPath(a.Exe)
	if err != nil {
		return spec, fmt.Errorf("%s not found", a.Exe)
	}
	args := append([]string{}, a.Args...)
	if a.Claude {
		// --add-dir takes several folders, so a flag with a value follows it.
		if extra.addDir != "" {
			args = append(args, "--add-dir", extra.addDir)
		}
		if extra.prompt != "" {
			args = append(args, "--append-system-prompt", extra.prompt)
		}
		switch {
		case fork:
			args = append(args, "--resume", extra.forkFrom, "--fork-session", "--session-id", claudeID)
		case resume:
			args = append(args, "--resume", claudeID)
		default:
			args = append(args, "--session-id", claudeID)
		}
		args = append(args, "--settings", settings)
	}
	// .cmd and .bat files (e.g. npm installs) have to run through cmd.exe.
	switch strings.ToLower(filepath.Ext(exe)) {
	case ".cmd", ".bat":
		comspec := os.Getenv("ComSpec")
		if comspec == "" {
			comspec = `C:\Windows\System32\cmd.exe`
		}
		spec.exe, spec.args = comspec, append([]string{"/c", exe}, args...)
	default:
		spec.exe, spec.args = exe, args
	}
	return spec, nil
}
