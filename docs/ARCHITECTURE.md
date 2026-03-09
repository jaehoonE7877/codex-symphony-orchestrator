# Architecture

## CLI Surface

The binary entrypoint is [`cmd/orchestrator/main.go`](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/cmd/orchestrator/main.go).

Implemented commands:

- `validate [--json] <WORKFLOW.md>`
- `team run --workflow <WORKFLOW.md> --issue-file <issue.json|issue.md> [--json]`
- `queue run --workflow <WORKFLOW.md> [--max-polls N] [--json]`
- `legacy import-spec --spec <file> --out <dir> [--json]`
- `legacy import-queue --config <file> --out <dir> [--json]`

`validate` loads and normalizes the workflow. `team run` executes one issue. `queue run` polls, selects, dispatches, and persists queue state.

## Workflow Loading

Workflow files are Markdown with optional YAML front matter separated by `---`. The front matter becomes runtime config, and the Markdown body becomes the prompt template.

Relative path handling:

- `tracker.source_file`, `tracker.source_dir`, and `workspace.root` resolve relative to the workflow file
- `~` expands to the user home directory
- bare `$ENV_NAME` values resolve from the environment

Key defaults:

- `polling.interval_ms`: `30000`
- `workspace.root`: `<tmp>/symphony_workspaces` when omitted
- `hooks.timeout_ms`: `60000`
- `agent.max_concurrent_agents`: `10`
- `agent.max_retry_backoff_ms`: `300000`
- `agent.max_turns`: `20`
- `codex.command`: `codex app-server`
- `codex.approval_policy`: `never`
- `codex.thread_sandbox`: `workspace-write`
- `codex.turn_timeout_ms`: `3600000`
- `codex.read_timeout_ms`: `5000`
- `codex.stall_timeout_ms`: `300000`
- `tracker.active_states`: `Todo`, `In Progress`
- `tracker.terminal_states`: `Closed`, `Cancelled`, `Canceled`, `Duplicate`, `Done`

The loader currently accepts only two tracker kinds in v1:

- `local-json`
- `local-files`

`agent.max_turns` is currently parsed and stored but not yet enforced by the `app-server` runner. That will matter when continuation semantics are added in a later phase.

## Template Surface

Prompt rendering is intentionally small and strict:

- `{{ issue.identifier }}`
- `{{ attempt }}`
- `{% if issue.requested_deliverables %}...{% else %}...{% endif %}`

Missing variables cause an error when rendered directly. Inside `{% if %}`, missing paths are treated as false.

## Tracker Adapters

### `local-json`

[`internal/tracker/localjson/localjson.go`](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/internal/tracker/localjson/localjson.go) accepts:

- a single object
- an array
- an object with `issues`
- an object with `tasks`

Nested `issue` and `task` objects are unwrapped before normalization.

### `local-files`

[`internal/tracker/localfiles/localfiles.go`](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/internal/tracker/localfiles/localfiles.go) walks `tracker.source_dir`, applies `include_globs`, and optionally recurses.

Important v1 detail:

- the directory walker defaults to `*.json`, `*.md`, `*.txt`
- `.json` files are delegated to the `local-json` loader
- `.md` and `.txt` files are parsed as standalone task files

Markdown issue parsing rules:

- front matter fields override inferred values
- the first `# ` heading becomes the title when `title` is absent
- the remaining body becomes `description`
- default state is `Todo`

Normalized issue fields live in [`internal/tracker/types.go`](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/internal/tracker/types.go).

## Queue Selection

Candidate selection is implemented in [`internal/orchestrator/selection.go`](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/internal/orchestrator/selection.go).

An issue is dispatchable only when:

- `identifier`, `title`, and `state` are present
- `auto_run` is not `false`
- the state is active and not terminal
- it is not already running
- it is not waiting for retry backoff
- it is not blocked by an unresolved dependency
- its fingerprint has changed since the last successful run, or it has never succeeded

Sort order:

1. lower `priority` first, with `0` treated as lowest priority
2. earlier `created_at`, then `updated_at`
3. lexicographic `identifier`

Failure backoff starts at 10 seconds and doubles up to `agent.max_retry_backoff_ms`.

## Workspace Lifecycle

Workspaces are managed by [`internal/workspace/manager.go`](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/internal/workspace/manager.go).

Path layout:

- workspace: `<workspace.root>/<sanitized-issue-identifier>`
- runtime root: `<workspace.root>/_orchestrator`

Hook order:

1. `after_create` only when the workspace directory was newly created
2. `before_run` before every attempt
3. `after_run` after every attempt
4. `before_remove` before workspace deletion

Hook execution contract:

- shell: `sh -lc`
- working directory: issue workspace
- timeout: `hooks.timeout_ms`

Hook environment variables:

- `WORKSPACE_PATH`
- `WORKFLOW_PATH`
- `ISSUE_ID`
- `ISSUE_IDENTIFIER`
- `ISSUE_TITLE`
- `ISSUE_STATE`
- `ISSUE_SOURCE_PATH`
- `ISSUE_ATTEMPT` for per-attempt hooks

Queue cleanup removes workspaces for terminal issues that are no longer running. If a running issue becomes terminal, the in-flight run is canceled and the workspace is removed after completion.

## Runner

The runtime adapter is [`internal/runner/appserver.go`](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/internal/runner/appserver.go).

Current behavior:

- starts `sh -lc "<codex.command>"`
- runs in the issue workspace
- initializes the app-server over JSON-RPC
- starts a thread, then starts a turn with the rendered prompt
- collects streamed assistant deltas into `final_message`
- tracks token usage from `thread/tokenUsage/updated`
- fails on non-completed turns, timeouts, or stalls

The orchestrator uses `codex app-server` as the default command.

## Persistence And Artifacts

Queue state is stored under the runtime root:

- `queue-state.json`
- `runtime-snapshot.json`

Per-run artifacts are written to:

```text
<workspace.root>/_orchestrator/runs/<sanitized-issue-identifier>/<UTC timestamp>/
```

Files written for each run:

- `manifest.json`: workflow metadata, normalized issue, hooks, runner result, error, timestamps
- `prompt.txt`: rendered prompt
- `summary.md`: operator-readable summary
- `final.txt`: final assistant message when present

`team run` and `queue run` share the same artifact writer.

## Team Run Semantics

`team run` loads the workflow for prompt rendering, workspace rules, hooks, and Codex runner settings. The issue itself comes from the explicit `--issue-file` argument, so `tracker.source_file` or `tracker.source_dir` are not used during a one-off team run.

## Legacy Importers

The compatibility layer lives in [`internal/compat/legacy/importer.go`](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/internal/compat/legacy/importer.go).

Behavior:

- `import-spec` collapses a legacy multi-agent team spec into one workflow and one imported issue
- `import-queue` maps legacy queue config fields into workflow front matter
- both commands write a `MIGRATION.md` note with warnings

The importer preserves intent where fields map cleanly, but unsupported behaviors still require manual follow-up.
