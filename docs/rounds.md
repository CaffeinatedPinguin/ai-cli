# Rounds from the orchestration skill

This page owns the `round` commands and the layout they expect. `start`, `status`, `wait`, `wait-any`
and `kill` are described in [usage](usage.md).

## Only OpenCode through Chaos CLI

Every agent in a round runs through OpenCode started by this CLI: workers (`round launch`),
explorers, audits and reviews (`round explore`), and the waiting for them (`round wait`, `round
wait-any`). Built-in subagents of the orchestrating client (a Claude subagent, `Agent`/`Task`,
`Explore`, `Plan`, `fork`, and similar) are forbidden for any part of the process, with no
exception. A full wave is handled by waiting, never by a built-in subagent.

## Setup

Use the [opencode-delegate skill](../skills/opencode-delegate/SKILL.md). If your client loads a copy
of the skill from its own skill directory, keep this checkout available for scripts and profiles.
The Bash scripts require GNU coreutils, including `timeout` and `sha256sum`. On Windows, run them with
Git Bash and keep its tools on the worker's `PATH`. Set `OPENCODE_BIN` to the real `opencode.exe`.

1. Set `CHAOS_TOOLS` to the absolute path of this checkout's `orchestration/` directory and set
   `ORCH_DATA` to a separate directory for project data.
2. Set `ROOT` in `$ORCH_DATA/specs/<project>/common/project.env` to the absolute directory
   containing the target repositories. On Windows, use forward slashes, e.g.
   `ROOT="C:/work/checkouts"`.
3. Use the [spec template](../orchestration/templates/spec.md) and
   [gate template](../orchestration/templates/gate.sh) to create
   `specs/<project>/<task>.v1.md` and `specs/<project>/common/test-<repo>.sh` in `ORCH_DATA`.
   Configure the gate to print `ALL-OK` as its final line after all checks pass.

```bash
chaos round launch --project demo --repo app --task first --round 1
chaos round wait-any --project demo --timeout 40m
bash "$CHAOS_TOOLS/scripts/filter.sh" demo first app
```

Use the CLI from this checkout with its scripts. The review wrapper `logrec.sh` uses
`chaos` on PATH or the executable selected by `CHAOS_BIN`. Rebuild when changing Go code.

Edit `orchestration/scripts/` directly to maintain gates, filters, logging and integration without
rebuilding the binary. Keep local specs, gates, worktrees, state and logs out of the tools checkout.

## Expected layout

`round` works on an existing orchestrator data directory (`--data` or `ORCH_DATA`), the project
specs and the orchestration tooling (`--tools` or `CHAOS_TOOLS`, default `<data>/../ai/orchestration`):

```text
<workspace>/                # ROOT from project.env
├── _wt/                    # worktrees created by round
└── <repo>/

<ai-cli checkout>/
├── agents/opencode/        # worker addition and explorer profile
├── orchestration/          # CHAOS_TOOLS: scripts and templates
└── skills/opencode-delegate/

<ORCH_DATA>/
├── specs/<project>/        # <task>.v<N>.md, q/<question>.md, common/, ref/<task>/
│   └── common/project.env
└── runs/                   # round state, copied logs, answers, gate cache
```

`specs/<project>` must exist. `runs/` is created on demand; the job state directory defaults to
`runs/.chaos-state` and can be overridden with `--state` or `CHAOS_STATE`.

## project.env

Optional `specs/<project>/common/project.env` accepts static `NAME=value` lines only (`$`, backticks,
`;`, `|`, `<`, `>`, `&` are rejected):

| Key | Default | Meaning |
|---|---|---|
| `ROOT` | parent of the tools checkout | Absolute workspace root that contains the repositories and `_wt/`. |
| `BASE_REF` | `main` | Git ref a new task worktree starts from (`BASE_REF_OVERRIDE` wins). |
| `MAX_PARALLEL` | `8` | Maximum rounds counted as running before a launch returns `WAVE FULL`. |
| `TEST_TIMEOUT` | `900` | Timeout in seconds passed to the round prompt for the fast gate. |
| `ROUND_TIMEOUT` | `3600` | Default OpenCode execution limit in seconds for task rounds. |

## round launch

```text
chaos round launch --project <name> --task <id> --round <n> --repo <repo> \
  [--spec-version <n>] [--model provider/model#variant] [--opencode <path>] [--data <dir>] [--tools <dir>] [--state <dir>]
```

`launch` reserves the round under an admission lock, prepares the worktree and starts a normal job
through `start --format id`. It prints one JSON round event.

- Round 1 creates the worktree `ROOT/_wt/<repo>-<task>` on branch `task/<task>` from `BASE_REF`, reads
  the newest `specs/<project>/<task>.v<N>.md`, lints the allowed and forbidden path sections, and
  copies the spec, optional `common/context.md` and optional `specs/<project>/ref/<task>/` tree into
  `.task/`.
- For a wider scope, write a new versioned spec and pass `--spec-version 2` on the next launch.
  Omitting this flag selects the newest file on the first round and keeps the previous copy on resume.
  A newer selection must pass lint. Earlier versions and conflicting retries are rejected.
  The round JSON stores the version and SHA-256. Keep old source files for audit.
- Round N > 1 requires round N-1 to be finalized (`done`) and continues its `sessionID` in the same
  worktree. A missing session in the previous job's `result.json` stops launch. Inspect the
  previous job or start a separate task. Previous reports are archived in `runs/` before launch.
- The model defaults to `opencode-go/deepseek-v4.1-flash`, with `#<VARIANT_OVERRIDE>` (`high` by
  default) appended when the value has no variant.
- The job runs as agent `worker`, with title `<task>-r<N>` and idempotency key
  `<project>/<task>/r<N>`.
- `.task/` and `.opencode/` must be ignored in the worktree; the command adds them to
  `.git/info/exclude` if needed.

Required tooling: `specs/<project>/common/test-<repo>.sh` or `common/test.sh`,
`<ROOT>/ai/agents/opencode/worker.md`, `<ROOT>/ai-cli/agents/opencode/worker-extra.md`,
and `<tools>/scripts/gate-run.sh`. The worker profile and ai-cli addition must be
present beside the target repository. The addition can be empty; its text is
appended after the shared profile. The generated copy substitutes the configured number of
seconds in the exact `timeout 900 bash .task/test.sh` command and permission. Both files
are read again for each round, including resumed worktrees. Project-specific
worker profiles are not used.

`ROOT` identifies the directory containing the target repository and its `ai`
and `ai-cli` siblings. `ORCH_DATA` (or `--data`) is a separate working-data
directory, for example `ai-data/`, containing specs, runs and state; it need
not be inside `ROOT`. Profile paths are resolved from `ROOT`, not from the
data directory or the shell's current directory. Configure `ROOT` explicitly
in `project.env` when the default derived from the tools checkout is wrong.

## round explore

```text
chaos round explore --project <name> --repo <repo> --question <qid> [--model ...] [--opencode ...]
```

Reads `specs/<project>/q/<qid>.md` (must be non-empty), creates a detached worktree under
`ROOT/_wt/.explore/<repo>/<project>/<qid>`, and asks the `explorer` profile to write
`.task/answer-<qid>.md` only. It uses agent `explorer`, idempotency key `<project>/explore/<qid>` and
a fixed 30-minute timeout.

On finalization the answer is published only when the worktree still points at the same commit, is
clean, and the answer is a non-empty regular file; the result goes to `runs/<qid>.answer.md`. An
existing answer or a dirty worktree is not overwritten. The explorer worktree is saved for
inspection.

## round status, doctor, wait-any and kill-round

- `chaos round doctor --project <name>` lists visible locks, incomplete launches and rounds
  needing attention as a JSON array. Locks may be live or shared between projects. Verify the
  owner and runner before any manual cleanup. Retry an interrupted launch with identical options.
- `round status` prints one JSON event per recorded round of the project, including
  `review_recorded` from `runs/log.jsonl`.
- `round wait-any` waits for one round that can be finalized or is ready for review and finalizes it. A round that still needs finalizing is returned before a finalized round that only waits for a review record, so one unreviewed round cannot starve the others.
  The default timeout is 40 minutes; on expiry it returns `heartbeat`, and `idle` when no round is
  active. Pending jobs are polled every 500 ms. New rounds are discovered on a full refresh every
  10 seconds and before returning a ready result or idle.
- `round kill-round` maps `--task`/`--round` or `--question` to the recorded job ID and runs the
  normal `kill`.

## Finalization

Finalization takes a per-job commit lock, copies `opencode.jsonl`, `opencode.stderr` and
`runner.log` into `runs/<stem>.*`, and then:

- for a task round, stages all changes and commits `wip <task> r<N>` with a
  `Chaos-Job: <job ID>` trailer. If the last commit already has that trailer and the worktree is
  dirty, it stops and asks for an inspection instead of committing again;
- for an explorer round, publishes the answer as described above.

The round state `runs/<stem>.state` is a single line: `starting <pid> <created-unix> <project>`,
`running <pid> <created-unix> <project>` or
`done <exit-code> <seconds> <project>`. A round must be finalized before the next round of the same
task can start.

## Locks and limits

- `runs/.locks/admission` protects slot reservation. A per-round `launch-<stem>` lock protects
  preparation and start. A confirmed completed, failed or cancelled job frees its slot even
  before finalization. This includes explorers. Starting, unknown, lost and legacy rounds without
  proof of exit still occupy slots. Always finalize with `wait-any` before resuming the same task.
- Running rounds are counted per project; at `MAX_PARALLEL` a launch fails with `WAVE FULL`.
- An orphaned lock directory must be inspected and removed by hand.

## Acceptance and integration

- The filter normally requires a clean worktree, a successful latest round and a new nonempty report.
  Both paths of a rename are checked. Failed work may still have a WIP snapshot for inspection.
- If an ordinary positive exit follows completed work, inspect the cause first. For an independent
  fresh check run `bash "$S/filter.sh" <project> <task> <repo> --verify-failed`. Timeout, cancellation,
  missing results and unconfirmed exits remain blocked. Review the diff and record the exact
  `pass(verified-exit-N)` marker. The original process result stays failed.
- Finalization checks the worktree after committing and records its HEAD. Untracked pnpm stores
  are excluded locally. Staged store changes block finalization and require inspection.
- A successful filter leaves `runs/<stem>.filtered` with the checked SHA. Review that exact commit.
  Run the filter again after any orchestrator fix. For a reviewed fix use `changes` with a positive
  fix count and a passing filter. Only record this combination when the fix is ready to integrate.
  Integration of recorded rounds requires a matching `approved_head` in the latest review and
  merges by SHA. Keep the task worktree until integration. Standalone branches without round
  metadata still use the branch tip. Finish existing waves before upgrading scripts and CLI together.
- Only a passing filter with zero orchestrator fixes can be recorded as accepted. Usage totals
  count step_finish events. Malformed history is reported with its line number.
- Cache hits do not consume the two full worker runs. Set `GATE_CONTEXT` consistently to a
  toolchain or environment identifier when those affect tests. Use `GATE_FRESH=1` to rerun.
- Use an integration worktree without pre-existing `.task` or `.opencode` directories.
  Untracked non-ignored files block integration and its final gate. Ignored build products
  can still affect tests. Use a fresh checkout for tests that require complete isolation.
- Failed conflict resolution leaves the worktree for inspection. Check the index, conflicting
  paths and temporary files before continuing. Binary and delete conflicts require manual review.
