---
name: start-reporter
description: Start the always-on reporter in this session (health check, weekday schedule, catch-up).
disable-model-invocation: true
---

# Start reporter

Run this whenever the always-open Claude Code session is (re)started. Run commands from the repo root.

## Steps

1. **Health check.** Run `go run ./cmd/reporter check`.
   - Exit 0: continue.
   - Exit 3: the Robinhood login expired. Ask the user to type `! go run ./cmd/reporter login` and finish the login in the browser, then run the check again.
   - Any other failure: show the error to the user and stop.

   Then run `gh auth status`. If it fails, ask the user to type `! gh auth login`, because the reporter needs it to open pull requests for its changes. Reports still work without it, so continue either way.

2. **Schedule.** Load the cron tools with ToolSearch `select:CronCreate,CronList`, then run CronList.
   - A job whose prompt is `/daily-report` already exists: keep it.
   - Otherwise, CronCreate with cron `35 15 * * 1-5` (3:35pm Central on weekdays, 35 minutes after the close), prompt `/daily-report`, recurring `true`.

   Tell the user the next run time from the tool result. Also tell them the job lasts only while this session stays open, and that it renews itself at Claude Code's 30-day limit.

3. **Catch up.** Follow `.claude/skills/daily-report/SKILL.md` now. It writes any sessions missed since the last finished report, or ends quietly if there are none.
