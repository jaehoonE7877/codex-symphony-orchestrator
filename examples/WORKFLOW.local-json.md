---
tracker:
  kind: local-json
  source_file: ./issues/sample-queue.json
  active_states:
    - Todo
    - In Progress
  terminal_states:
    - Done
    - Closed
    - Cancelled
polling:
  interval_ms: 30000
workspace:
  root: ./workspaces
agent:
  max_concurrent_agents: 2
  max_retry_backoff_ms: 300000
  max_turns: 20
  max_concurrent_agents_by_state:
    in progress: 1
codex:
  command: codex app-server
  approval_policy: never
  thread_sandbox: workspace-write
  turn_timeout_ms: 3600000
  read_timeout_ms: 5000
  stall_timeout_ms: 300000
---
You are working on issue {{ issue.identifier }}.

Title: {{ issue.title }}

State: {{ issue.state }}

Description:
{{ issue.description }}

{% if issue.labels %}
Labels: {{ issue.labels }}
{% endif %}

{% if issue.requested_deliverables %}
Requested deliverables:
{{ issue.requested_deliverables }}
{% endif %}

Source file: {{ issue.source_path }}

{% if attempt %}
This is retry attempt {{ attempt }}. Check the previous run artifacts in the workspace runtime directory before changing course.
{% endif %}

Work only inside the current workspace. Keep changes small, leave a concise final message, and stop when the requested deliverables are complete.
