package bot

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Claude runs one Claude Code job headless.
type Claude interface {
	Run(ctx context.Context, name, prompt string, tools []string, effort string) error
}

// CLI runs `claude -p` in the repo. Permission mode dontAsk denies every tool
// not on the job's allowlist without prompting (no one is there to answer),
// and the project's deny rules and the rh-guard hook still apply. Never pass
// --bare (it skips hooks) or bypassPermissions.
type CLI struct {
	Bin     string // claude executable
	Dir     string // repo root
	LogDir  string // one log file per job
	Timeout time.Duration
	Now     func() time.Time
}

// Args returns the command-line arguments for one job. The prompt goes on
// stdin, because --allowedTools takes the rest of the arguments.
func Args(tools []string, effort string) []string {
	args := []string{"-p", "--permission-mode", "dontAsk", "--no-session-persistence", "--output-format", "text"}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	return append(append(args, "--allowedTools"), tools...)
}

func (c CLI) Run(ctx context.Context, name, prompt string, tools []string, effort string) error {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	if err := os.MkdirAll(c.LogDir, 0o755); err != nil {
		return err
	}
	logPath := filepath.Join(c.LogDir, c.Now().Format("2006-01-02-1504")+"-"+name+".log")
	f, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer f.Close()
	fmt.Fprintf(f, "$ claude %s  <<< %q\n\n", strings.Join(Args(tools, effort), " "), prompt)
	cmd := exec.CommandContext(ctx, c.Bin, Args(tools, effort)...)
	cmd.Dir = c.Dir
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("claude %s: %w (log: %s)", name, err, logPath)
	}
	return nil
}

const notifyCmd = "powershell -NoProfile -ExecutionPolicy Bypass -File scripts/notify.ps1"

// TradeTools is everything /trade-run needs, and nothing more. Edit(path)
// rules cover every file-writing tool (Write(path) rules are ignored).
var TradeTools = []string{
	"Read", "Glob", "Grep", "WebSearch",
	"Edit(trading/proposals/**)",
	"Bash(go run ./cmd/trader scan *)", "Bash(go run ./cmd/trader run *)",
	"Bash(go run ./cmd/trader status*)", "Bash(go run ./cmd/trader stop *)",
	"Bash(" + notifyCmd + " *)",
}

// ReportTools is everything /daily-report needs: writing reports, settling
// the paper day, and the self-improvement step, which commits to an agent/
// branch and opens a pull request (pushes go to agent/ branches only).
var ReportTools = []string{
	"Read", "Glob", "Grep", "WebSearch",
	"Edit(reports/**)",
	"Bash(go run ./cmd/reporter *)", "Bash(go run ./cmd/trader settle *)",
	"Bash(go test *)", "Bash(go vet *)", "Bash(gofmt *)",
	"Edit(.claude/skills/**)", "Edit(CLAUDE.md)", "Edit(docs/**)",
	"Edit(internal/report/**)", "Edit(cmd/reporter/**)",
	"Bash(git status*)", "Bash(git diff*)", "Bash(git log*)", "Bash(git branch*)", "Bash(git rev-parse*)",
	"Bash(git switch *)", "Bash(git checkout *)", "Bash(git add *)", "Bash(git commit *)",
	"Bash(git push -u origin agent/*)", "Bash(gh pr list*)", "Bash(gh pr create *)", "Bash(gh auth status*)",
	"Bash(" + notifyCmd + " *)",
}
