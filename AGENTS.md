# AGENTS.md — ai-cli

Chaos CLI: a Go command-line runner for independent OpenCode rounds on Windows and Linux. It starts
detached workers, tracks their state locally, and drives the orchestration skill's rounds and
explorer questions.

Domain: ../ai/domains/devops/AGENTS.md (generic rules; this file adds only local ones)

## Read when

| Task | Read |
|---|---|
| Run, debug or script a round | `README.md`, `docs/usage.md` |
| Change `round` commands or the orchestrator contract | `docs/rounds.md` |
| Change process handling for Windows or Linux | `internal/platform/`, `docs/usage.md#timeouts` |
| Cut the first release | `README.md#status`, `docs/verification.md` |

## Local rules

- Go 1.22, standard library only. Do not add modules without asking; `go.mod` has no requirements.
- Keep OS-specific process code in `internal/platform`, split by file, and keep both Windows and
  Linux behavior documented in `docs/usage.md`.
- The round commands and their file layout are a contract with the tooling in `orchestration/`.
  Update `docs/rounds.md` when changing the contract.
- State directories contain prompt text and full OpenCode output. Never commit them, never put
  secrets in prompts.
- Workflow actions are pinned to full commit SHAs; Dependabot updates them. Do not edit a SHA by
  hand and do not loosen the repository action policy to make a check pass.
- `docs/verification.md` is evidence, not a wish list: record only what was actually run.

## Verify

- `bash scripts/ci.sh` (Git Bash on Windows) — show the command and output
- `go test ./...` — show the command and output
- `docker build --output type=local,dest=./bin .` — cross-platform build and tests, show the output

## Never

- Use a built-in subagent of the client (Claude subagent, `Agent`/`Task`, `Explore`, `Plan`, `fork`) for any
  orchestration work; all agents run only as OpenCode through `chaos round …` (`docs/rounds.md`)
- Commit `probe-state/`, `prompt.txt`, `bin/`, `chaos` or `chaos.exe` (ignored by `.gitignore`)
- Put secrets or private data in prompts or committed state
- Push to `main` or merge without a green `ci-required`
