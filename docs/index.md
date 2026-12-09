# ai-cli docs index

One line per document: `file — what it owns — read when`. Keep this order and update the page
when a file is added, renamed or removed.

| File | Owns | Read when |
|---|---|---|
| `docs/usage.md` | Job lifecycle, timeouts, cancellation, state files and recovery rules | you run, debug or script `start`, `status`, `wait`, `wait-any` or `kill` |
| `docs/rounds.md` | Orchestrator integration: worktrees, project layout, `round` commands and finalization | you change `round` behavior or connect a project to the orchestrator |
| `docs/verification.md` | The dated verification log and what remains unverified | you need evidence of what was actually tested |

## Rules

- One line per file; no nested lists, no status.
- Point at the owner of a fact; do not repeat the fact here.
- Every link resolves in a fresh clone.
