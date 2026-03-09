---
identifier: DOCS-201
title: Document local-files issue format
state: Todo
priority: 2
labels:
  - docs
  - local-files
requested_deliverables:
  - README.md
  - docs/ARCHITECTURE.md
auto_run: true
blocked_by:
  - identifier: DOCS-101
    state: Done
---
# Document local-files issue format

Explain how Markdown issues are normalized by the `local-files` tracker.

Acceptance criteria:

- Mention that front matter is optional.
- Mention that the first `#` heading becomes the title when `title` is omitted.
- Mention that the remaining body becomes `description`.
