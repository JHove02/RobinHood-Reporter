---
name: cleanup-reports
description: Delete reports older than last week (keeps the current and previous week).
disable-model-invocation: true
---

# Clean up reports

Retention rule: keep reports from the current week and last week (weeks start Monday); delete older ones. `scripts/cleanup-reports.ps1` owns the rule. It only touches `reports/YYYY-MM-DD.md` and `reports/YYYY-MM-DD/`, and keeps everything else, including `reports/concepts.json`, the record that stops concepts from repeating. Run commands from the repo root.

## Steps

1. **Preview.** Run `powershell -NoProfile -ExecutionPolicy Bypass -File scripts/cleanup-reports.ps1 -DryRun`. It prints the cutoff date and each report it would remove.
2. **Clean.** If the preview lists anything, run the same command without `-DryRun`. Done when its output shows `removed` for every item the preview listed, or `nothing older than <cutoff>`.
3. **Report** the cutoff and what was removed in one line.
