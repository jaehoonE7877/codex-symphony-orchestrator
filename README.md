# Codex Symphony Orchestrator

Small Go CLI for validating a workflow, running one issue through `codex app-server`, or polling a local queue of issues.

## Requirements

- macOS
- Go 1.25+
- `codex` on `PATH` for `team run` and `queue run`

## Commands

```bash
go run ./cmd/orchestrator validate [--json] <WORKFLOW.md>
go run ./cmd/orchestrator team run --workflow <WORKFLOW.md> --issue-file <issue.json|issue.md> [--json]
go run ./cmd/orchestrator queue run --workflow <WORKFLOW.md> [--max-polls N] [--json]
go run ./cmd/orchestrator legacy import-spec --spec <file> --out <dir> [--json]
go run ./cmd/orchestrator legacy import-queue --config <file> --out <dir> [--json]
```

## Quick Start

Validate the sample workflow:

```bash
go run ./cmd/orchestrator validate examples/WORKFLOW.local-json.md
```

Run a single Markdown issue:

```bash
go run ./cmd/orchestrator team run \
  --workflow examples/WORKFLOW.local-json.md \
  --issue-file examples/issues/sample-issue.md
```

`team run` uses the workflow for prompt/runtime settings, but it reads the actual issue payload from `--issue-file`. It does not consume `tracker.source_file` or `tracker.source_dir`.

Poll the sample local JSON queue once:

```bash
go run ./cmd/orchestrator queue run \
  --workflow examples/WORKFLOW.local-json.md \
  --max-polls 1 \
  --json
```

`queue run` will start `codex app-server` for runnable issues. Add `--max-polls 1` when you want one pass instead of a long-lived poller.

## Workflow Contract

Workflows are Markdown files with YAML front matter plus a prompt body. Relative paths resolve from the workflow file location.

Core front matter:

- `tracker.kind`: `local-json` or `local-files`
- `tracker.source_file` for `local-json`
- `tracker.source_dir` for `local-files`
- `workspace.root`: recommended explicitly; when omitted, the loader falls back to a temp directory
- `codex.command`: optional; defaults to `codex app-server`

Supported front matter blocks:

- `tracker`: source path, include globs, recurse, active states, terminal states
- `polling`: `interval_ms`
- `workspace`: `root`
- `hooks`: `after_create`, `before_run`, `after_run`, `before_remove`, `timeout_ms`
- `agent`: concurrency, retry backoff, per-state concurrency limits, and a reserved `max_turns` field
- `codex`: command, approval policy, sandbox, timeouts, model settings, instructions, ephemeral mode

Current v1 note: `agent.max_turns` is parsed and preserved in the workflow contract, but continuation-level enforcement is not implemented yet.

Prompt templates support:

- `{{ issue.field }}`
- `{% if issue.field %}...{% else %}...{% endif %}`
- `{{ attempt }}` on retries

Missing variables fail rendering unless they are only used inside a false `{% if %}` branch.

## Trackers

`local-json` reads a single JSON file and accepts:

- one issue object
- an array of issue objects
- an object with `issues` or `tasks`

`local-files` walks a directory and normalizes:

- `.md` and `.txt` task files
- `.json` issue files using the same normalization rules as `local-json`

Shared issue fields:

- `identifier`, `title`, `description`, `priority`, `state`
- `labels`, `blocked_by`, `requested_deliverables`, `auto_run`
- `created_at`, `updated_at`

`team run` accepts exactly one JSON issue or one Markdown/text task file. `queue run` uses the tracker declared in the workflow.

## Runtime Layout

Per-issue workspaces live at:

```text
<workspace.root>/<sanitized-issue-identifier>
```

Runtime state and run artifacts live at:

```text
<workspace.root>/_orchestrator/queue-state.json
<workspace.root>/_orchestrator/runtime-snapshot.json
<workspace.root>/_orchestrator/runs/<issue>/<timestamp>/
```

Each run directory contains:

- `manifest.json`
- `prompt.txt`
- `summary.md`
- `final.txt` when the runner produced a final message

Hooks run with `sh -lc` from the workspace directory.

## Legacy Imports

- `legacy import-spec` converts a legacy team spec JSON into `WORKFLOW.md`, `issues/imported-issue.json`, and `MIGRATION.md`
- `legacy import-queue` converts a legacy queue JSON into `WORKFLOW.md` and `MIGRATION.md`

Imported workflows still need manual review, especially when the old config depended on multiple agents or unsupported tracker kinds.

More detail: [docs/ARCHITECTURE.md](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/docs/ARCHITECTURE.md)
