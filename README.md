# ai-cli

> Chaos CLI: a Go command-line runner for independent OpenCode rounds on Windows and Linux, with launch, status, wait, cancel and session continuation.

[![ci](https://github.com/CaffeinatedPinguin/ai-cli/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/CaffeinatedPinguin/ai-cli/actions/workflows/ci.yml)
[![license](https://img.shields.io/github/license/CaffeinatedPinguin/ai-cli)](LICENSE)

**Status:** working prototype, maintained by one person, best effort. Each release ships `chaos.exe` and `chaos` with `sha256sums.txt`; see [Installation](#installation).

`chaos` starts one OpenCode worker per round, detached from the terminal, with its own state directory, timeout and cancellation. The `round` commands run parallel worker rounds and explorer questions in separate Git worktrees. This checkout also includes the [delegation skill](skills/opencode-delegate/SKILL.md) and its editable scripts for acceptance gates, recording verdicts and integration. See the [orchestration setup](docs/rounds.md#setup).

## Features

- `start` runs one OpenCode round in a directory with its own state; output is JSON or a bare job ID.
- `status`, `wait` and `wait-any` read local state only; no server and no background daemon.
- `kill` cancels one round through its runner and waits for confirmation (`cancelled`, exit code 130).
- `--session` continues an OpenCode session; `--key` makes a repeated start idempotent.
- `round launch|explore|status|doctor|wait-any|kill-round` work on an existing orchestrator data directory and prepare Git worktrees.
- Windows (no console window, `taskkill /t /f`) and Linux (process-group signal) with no third-party Go dependencies.

## Requirements

- Go 1.22 or newer to build.
- A working OpenCode installation and model.
- Git, for the `round` commands (worktrees).
- Docker only if you want both binaries without a local Go toolchain.

## Installation

Download `chaos.exe` or `chaos` from the [latest release](https://github.com/CaffeinatedPinguin/ai-cli/releases/latest) and check it against `sha256sums.txt`. The binaries are unsigned, so compare the checksum before running them.

Or build from source. Windows:

```powershell
go build -o chaos.exe .
```

Linux:

```sh
go build -o chaos .
```

Without Go, Docker tests and builds both binaries (Linux inside the container, output for Windows amd64 and Linux amd64):

```sh
docker build --output type=local,dest=./bin .
```

The result is `bin/chaos.exe` and `bin/chaos`. The first build pulls the Go build image declared in the `Dockerfile`; the CLI itself does not need Docker. Build the binary for each platform separately; there are no Go module dependencies to download.

On Windows the runner starts OpenCode without a console window (`CREATE_NO_WINDOW`) and redirects its output to the round logs. Point `--opencode` at the real `opencode.exe`, not the npm `opencode.cmd` shim; with the npm install it is `$env:APPDATA\npm\node_modules\@opencode\cli\bin\opencode.exe`.

## Quick start

Run from the project directory. Create a short prompt file and use a separate working directory and a model that works in your OpenCode setup.

Windows:

```powershell
Set-Content -Encoding utf8 prompt.txt 'Answer OK only.'
./chaos.exe start --state ./probe-state --dir . --prompt-file ./prompt.txt --opencode "$env:APPDATA\npm\node_modules\@opencode\cli\bin\opencode.exe" --model 'opencode-go/deepseek-v4.1-flash#high'
```

Linux:

```sh
printf 'Answer OK only.\n' > prompt.txt
./chaos start --state ./probe-state --dir . --prompt-file ./prompt.txt --model 'opencode-go/deepseek-v4.1-flash#high'
```

The command prints JSON with an `id`. Use that ID:

```text
chaos status --state ./probe-state --id <ID>
chaos wait --state ./probe-state --id <ID> --timeout 10m
chaos status --state ./probe-state
```

`wait` polls local state every 200 ms. A `wait` timeout does not stop the round. `--round-timeout 1h` limits the OpenCode run independently of the wait: after the limit Chaos signals the process group on Linux or runs `taskkill /t /f` on Windows. A confirmed stop gives `failed` with `exit_code: 124`; an unconfirmed stop gives `unknown`, so inspect the processes before retrying. Exit code 0 means the process ended correctly, not that the model did the work correctly.

## Commands

| Command | Purpose |
|---|---|
| `start` | Start one OpenCode round in `--dir` with `--prompt-file`; requires `--state`. |
| `status` | Show one job (`--id`) or list all known jobs (`--state` only). |
| `wait` | Wait for one job to finish; `--timeout` defaults to 30m. |
| `wait-any` | Wait for the first of several jobs (`--id` list) to finish. |
| `kill` | Ask a runner to cancel one job and wait for confirmation. |
| `round launch` | Start a task round in a Git worktree (`--project`, `--task`, `--round`, `--repo`). |
| `round explore` | Answer one explorer question (`--question`, `specs/<project>/q/<id>.md`). |
| `round status` | Show the rounds recorded for a project. |
| `round wait-any` | Wait for one round to reach a finalizable state. |
| `round kill-round` | Cancel a task round or an explorer question. |

`internal-run` is the detached runner started by `start`; do not call it directly.

## Configuration

| Flag or variable | Default | Description |
|---|---|---|
| `--state` | - | Directory for job data (required for `start`, `status`, `wait`, `kill`). |
| `--dir` | - | OpenCode working directory for `start` (required). |
| `--prompt-file` | - | UTF-8 prompt file for `start` (required). |
| `--opencode` / `OPENCODE_BIN` | `opencode` | OpenCode executable. |
| `--model` | OpenCode default | `provider/model#variant` passed to `opencode run`. |
| `--session` | - | OpenCode session ID to continue. |
| `--agent` | - | OpenCode agent passed to `opencode run`. |
| `--title` | - | Human-readable round title. |
| `--round-timeout` | `0` (no limit) | Maximum OpenCode execution time. |
| `--key` | - | Idempotency key; a repeated start with the same request returns the same job. |
| `--format` | `json` | `start`: `json` or `id`; `status`/`wait`/`wait-any`: `json` or `fields`. |
| `ORCH_DATA` | - | Orchestrator data directory for `round` (contains `specs/` and `runs/`). |
| `CHAOS_TOOLS` | `<ORCH_DATA>/../ai/orchestration` | Set to this checkout's `orchestration/` directory to use the bundled skill and scripts. |
| `CHAOS_STATE` | `runs/.chaos-state` | Override the job state directory for `round`. |
| `BASE_REF_OVERRIDE` | `main` | Git base ref for new round worktrees. |
| `VARIANT_OVERRIDE` | `high` | Model variant appended when `--model` has no `#variant`. |

`round` also reads `specs/<project>/common/project.env` (`ROOT`, `BASE_REF`, `MAX_PARALLEL`, `TEST_TIMEOUT`, `ROUND_TIMEOUT`).

## Script output

`start --format id` prints one job ID. `status --id <ID> --format fields`, `wait --format fields` and `wait-any --format fields` print one record: ID, state and the overall exit code separated by tabs. For a non-terminal status the exit code is a placeholder, so interpret the state. Errors exit with a non-zero process code; JSON stays the default.

## State files

Each round writes its files under `<state>/<ID>/`: `state.json` (transition state and runner PID), `result.json` (terminal state, exit code, `finished_at`, last top-level `sessionID`), `opencode.jsonl` (event stream), `opencode.stderr` and `runner.log`.

They contain the prompt text and the OpenCode output. Keep the state directory private, do not add it to Git and do not put secrets in prompts. See [docs/usage.md](docs/usage.md) for the lifecycle, timeout and recovery rules.

## Limitations

- SSH profiles and a remote wrapper are not implemented; the remote host is driven with plain OpenSSH (see [docs/usage.md](docs/usage.md#detached-ssh-runs)).
- The prototype shares the OpenCode configuration and database.
- Nothing prevents concurrent rounds on the same OpenCode session.
- `unknown` and `lost` describe what the CLI could not prove; inspect the machine before retrying.

## Documentation

Start at [docs/index.md](docs/index.md): [usage](docs/usage.md) (lifecycle, state and recovery), [rounds](docs/rounds.md) (orchestrator integration) and [verification](docs/verification.md) (test results and gaps).

## Support

Bug reports and feature requests: [open an issue](https://github.com/CaffeinatedPinguin/ai-cli/issues/new/choose) using a form. Pull requests from outside contributors are not accepted. Contributing: [CONTRIBUTING.md](CONTRIBUTING.md).

## Security

Report vulnerabilities privately. See [SECURITY.md](SECURITY.md). Do not open public issues for security problems.

## License

[MIT](LICENSE) © CaffeinatedPinguin
