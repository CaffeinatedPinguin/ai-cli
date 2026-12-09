# Usage, state and recovery

This page owns the behavior behind `start`, `status`, `wait`, `wait-any` and `kill`. The command
list and flags are in the [README](../README.md#commands).

## Job lifecycle

`start` writes the job configuration and an initial `state.json` with state `pending`, then starts a
detached `internal-run` process for that directory. The runner writes `running` with its PID and
process identity, runs OpenCode, and writes `result.json` plus the final `state.json`.

| State | Meaning |
|---|---|
| `pending` | The job directory exists but no runner has confirmed the start. Older than 30 seconds without a runner it becomes `unknown`. |
| `running` | A runner owns the job. If the recorded PID identity is not alive, readers report `lost` or `unknown` instead. |
| `completed` | OpenCode exited with code 0. |
| `failed` | OpenCode exited with a non-zero code, the runner failed, or the round timed out (exit code 124). |
| `cancelled` | The cancellation request was confirmed by the runner (exit code 130). |
| `lost` | The runner with the recorded PID identity exited before writing `result.json`. |
| `unknown` | The CLI cannot prove the outcome: missing state, missing process identity, no permission to check the process, or an unconfirmed timeout/stop. |

`status`, `wait` and `wait-any` never fabricate a persisted result. They only report `lost` after
confirming that the recorded runner process has exited, and only report `unknown` when they cannot
check it. The PID is stored together with the process creation time (and the boot ID on Linux) to
limit the risk of PID reuse. Rounds written by an older version without `state.json` stay `unknown`.

## Timeouts

`--round-timeout` limits the OpenCode execution, independently of how long a client waits. After the
limit Chaos signals the worker's process group on Linux or runs `taskkill /t /f` on Windows. A
confirmed stop produces `failed` with `exit_code: 124`; an unconfirmed stop produces `unknown` and
requires inspecting the processes before a retry. This covers ordinary children that stay in the
process group or tree.

The `wait`/`wait-any` timeout only stops the client's wait. It does not stop the round; use `kill`
for that.

## Cancellation

`kill --state <dir> --id <ID>` asks the existing runner to stop exactly that job. The ID is one
Chaos job, that is one worker run. The OpenCode session stays stored and can be used by the next
round. Confirmation is `cancelled` with exit code 130, and a repeat for an already cancelled job
returns the same result. When the confirmation does not arrive before `--timeout`, check `status` or
retry `kill`. The command refuses jobs from an older runner that does not support cancellation, and
it refuses when the recorded PID identity is not alive.

## State files

`<state>/<ID>/` contains:

| File | Contents |
|---|---|
| `job.json` | The request: directory, OpenCode path, agent, title, model, session, prompt and timeout. |
| `state.json` | The transition state and the runner PID with its identity. |
| `result.json` | The terminal result: state, exit code, `finished_at`, last top-level `sessionID`. |
| `opencode.jsonl` | The OpenCode JSON event stream. |
| `opencode.stderr` | OpenCode error output. |
| `runner.log` | The runner process output and errors. |
| `cancel/` | Present when a cancellation was requested; checked by the runner every 200 ms. |

JSON files are written through a temporary file in the same directory, `Sync` and `Rename`. This
reduces the risk of a partial write, but Go does not guarantee atomic replacement on every
filesystem and platform.

State files contain the prompt text and the full OpenCode output. Keep the state directory private,
never add it to Git, never put secrets in prompts, and delete the data deliberately after a run.

## Script output

`start --format id` prints one job ID. `status --id <ID> --format fields`, `wait --format fields` and
`wait-any --format fields` print one record: ID, state and the overall exit code separated by tabs.
For a non-terminal status the exit code is a placeholder, so interpret the state. Errors exit with a
non-zero process code. JSON is the default output.

`status --state <dir>` without `--id` lists every recognized round with its ID, state, title, agent,
worktree path (`--dir`) and idempotency key.

## Sessions and concurrency

`sessionID` is a result field. For the next `start`, pass `--session <sessionID>` with a new prompt
file and check that OpenCode remembers the earlier message. `--agent` and `--title` are passed to
`opencode run`. Run parallel attempts in separate working directories and with different sessions:
nothing prevents concurrent rounds on the same OpenCode session.

## Idempotency key

`--key <value>` reserves a repeat with exactly the same directory, prompt, agent, title, model,
session and OpenCode path. A later start with that key returns the same ID; a different request with
the same key fails. The reservation is a file created exclusively, so a parallel start does not
create a second job. A failure between writing the reservation and starting the runner can leave an
incomplete reservation; the CLI then returns `unknown` or an explicit reservation error instead of
starting a second round.

## Detached SSH runs

Install or build the same binary on the server and use the existing OpenSSH client. Start
`chaos start` remotely with absolute paths available on the server, save the returned ID, then close
the SSH connection. Reconnect after a while and check `status` and the logs. This is a real
detachment test: do not assume its result, especially on Windows. In this version the remote command
is run directly; SSH profiles and a local wrapper are not implemented yet.
