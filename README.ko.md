# Codex Symphony Orchestrator

워크플로 검증, 단일 이슈 실행, 로컬 이슈 큐 폴링을 위한 macOS 우선 Go CLI입니다. 실행 엔진은 기본적으로 `codex app-server`를 사용합니다.

## 요구 사항

- macOS
- Go 1.25+
- `team run`, `queue run` 실행을 위한 `PATH` 상의 `codex`

## 명령어

```bash
go run ./cmd/orchestrator validate [--json] <WORKFLOW.md>
go run ./cmd/orchestrator team run --workflow <WORKFLOW.md> --issue-file <issue.json|issue.md> [--json]
go run ./cmd/orchestrator queue run --workflow <WORKFLOW.md> [--max-polls N] [--json]
go run ./cmd/orchestrator legacy import-spec --spec <file> --out <dir> [--json]
go run ./cmd/orchestrator legacy import-queue --config <file> --out <dir> [--json]
```

## 빠른 시작

샘플 워크플로를 검증합니다.

```bash
go run ./cmd/orchestrator validate examples/WORKFLOW.local-json.md
```

단일 Markdown 이슈를 실행합니다.

```bash
go run ./cmd/orchestrator team run \
  --workflow examples/WORKFLOW.local-json.md \
  --issue-file examples/issues/sample-issue.md
```

`team run`은 프롬프트와 런타임 설정을 위해 워크플로를 읽지만, 실제 이슈 데이터는 `--issue-file`에서만 읽습니다. 따라서 `tracker.source_file`, `tracker.source_dir`는 one-off 실행에서 사용되지 않습니다.

샘플 local JSON 큐를 한 번만 폴링합니다.

```bash
go run ./cmd/orchestrator queue run \
  --workflow examples/WORKFLOW.local-json.md \
  --max-polls 1 \
  --json
```

`queue run`은 실행 가능한 이슈를 찾으면 `codex app-server`를 시작합니다. 지속 폴링이 아니라 단발 실행이 필요하면 `--max-polls 1`을 사용하면 됩니다.

## WORKFLOW 계약

워크플로는 YAML front matter와 프롬프트 본문을 가진 Markdown 파일입니다. 상대 경로는 워크플로 파일 위치를 기준으로 해석됩니다.

핵심 front matter:

- `tracker.kind`: `local-json` 또는 `local-files`
- `tracker.source_file`: `local-json`에서 필수
- `tracker.source_dir`: `local-files`에서 필수
- `workspace.root`: 명시 권장, 생략 시 임시 디렉터리로 대체
- `codex.command`: 선택, 기본값은 `codex app-server`

지원하는 front matter 블록:

- `tracker`: source path, include globs, recurse, active states, terminal states
- `polling`: `interval_ms`
- `workspace`: `root`
- `hooks`: `after_create`, `before_run`, `after_run`, `before_remove`, `timeout_ms`
- `agent`: concurrency, retry backoff, per-state concurrency limits, 예약된 `max_turns`
- `codex`: command, approval policy, sandbox, timeouts, model settings, instructions, ephemeral mode

현재 v1에서는 `agent.max_turns`를 파싱하고 보존하지만, continuation 수준의 강제는 아직 구현되지 않았습니다.

프롬프트 템플릿은 아래 표면을 지원합니다.

- `{{ issue.field }}`
- `{% if issue.field %}...{% else %}...{% endif %}`
- 재시도 시 `{{ attempt }}`

존재하지 않는 변수는 false 분기 내부에만 있지 않다면 렌더링 실패로 처리됩니다.

## 트래커

`local-json`은 단일 JSON 파일을 읽고 아래 형태를 지원합니다.

- 단일 이슈 객체
- 이슈 객체 배열
- `issues` 또는 `tasks` 키를 가진 객체

`local-files`는 디렉터리를 순회하며 아래 파일을 정규화합니다.

- `.md`, `.txt` 작업 파일
- `local-json`과 동일한 규칙으로 읽는 `.json` 이슈 파일

공통 이슈 필드:

- `identifier`, `title`, `description`, `priority`, `state`
- `labels`, `blocked_by`, `requested_deliverables`, `auto_run`
- `created_at`, `updated_at`

`team run`은 정확히 하나의 JSON 이슈 또는 하나의 Markdown/Text 작업 파일만 받습니다. `queue run`은 워크플로에 선언된 tracker를 사용합니다.

## 런타임 레이아웃

이슈별 워크스페이스 경로:

```text
<workspace.root>/<sanitized-issue-identifier>
```

런타임 상태와 산출물 경로:

```text
<workspace.root>/_orchestrator/queue-state.json
<workspace.root>/_orchestrator/runtime-snapshot.json
<workspace.root>/_orchestrator/runs/<issue>/<timestamp>/
```

각 run 디렉터리에는 다음 파일이 생성됩니다.

- `manifest.json`
- `prompt.txt`
- `summary.md`
- 러너가 최종 메시지를 만들었을 때 `final.txt`

hook는 워크스페이스 디렉터리에서 `sh -lc`로 실행됩니다.

## 레거시 변환

- `legacy import-spec`: 기존 team spec JSON을 `WORKFLOW.md`, `issues/imported-issue.json`, `MIGRATION.md`로 변환
- `legacy import-queue`: 기존 queue config JSON을 `WORKFLOW.md`, `MIGRATION.md`로 변환

기존 설정이 다중 에이전트 흐름이나 미지원 tracker kind에 의존했다면, 변환된 결과는 수동 검토가 필요합니다.

더 자세한 내용은 [docs/ARCHITECTURE.md](/Users/jaehoonseo/Desktop/JaehoonE/Codex-Team/docs/ARCHITECTURE.md)를 보면 됩니다.
