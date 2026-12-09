# Rounds from the orchestration skill

This page owns the `round` commands and the layout they expect. `start`, `status`, `wait`, `wait-any`
and `kill` are described in [usage](usage.md).

## Expected layout

`round` works on an existing orchestrator data directory (`--data` or `ORCH_DATA`), the project
specs and the orchestration tooling (`--tools` or `CHAOS_TOOLS`, default `<data>/../ai/orchestration`):

```text
<workspace>/                # ROOT from project.env
├── ai/orchestration/       # CHAOS_TOOLS: agents/ and scripts/gate-run.sh
├── _wt/                    # worktrees created by round
└── <repo>/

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
| `ROOT` | parent of `ai/` | Absolute workspace root that contains the repositories and `_wt/`. |
| `BASE_REF` | `main` | Git ref a new task worktree starts from (`BASE_REF_OVERRIDE` wins). |
| `MAX_PARALLEL` | `8` | Maximum rounds counted as running before a launch returns `WAVE FULL`. |
| `TEST_TIMEOUT` | `900` | Timeout in seconds passed to the round prompt for the fast gate. |
| `ROUND_TIMEOUT` | `3600` | Default OpenCode execution limit in seconds for task rounds. |

## round launch

```text
chaos round launch --project <name> --task <id> --round <n> --repo <repo> \
  [--model provider/model#variant] [--opencode <path>] [--data <dir>] [--tools <dir>] [--state <dir>]
```

`launch` reserves the round under an admission lock, prepares the worktree and starts a normal job
through `start --format id`. It prints one JSON round event.

- Round 1 creates the worktree `ROOT/_wt/<repo>-<task>` on branch `task/<task>` from `BASE_REF`, reads
  the newest `specs/<project>/<task>.v<N>.md`, lints the allowed and forbidden path sections, and
  copies the spec, optional `common/context.md` and optional `specs/<project>/ref/<task>/` tree into
  `.task/`.
- Round N > 1 requires round N-1 to be finalized (`done`) and continues its `sessionID` in the same
  worktree.
- The model defaults to `opencode-go/deepseek-v4.1-flash`, with `#<VARIANT_OVERRIDE>` (`high` by
  default) appended when the value has no variant.
- The job runs as agent `worker`, with title `<task>-r<N>` and idempotency key
  `<project>/<task>/r<N>`.
- `.task/` and `.opencode/` must be ignored in the worktree; the command adds them to
  `.git/info/exclude` if needed.

Required tooling: `specs/<project>/common/test-<repo>.sh` or `common/test.sh`,
`specs/<project>/common/worker.md` or `<tools>/../agents/opencode/worker.md`, and
`<tools>/scripts/gate-run.sh`.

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

## round status, wait-any and kill-round

- `round status` prints one JSON event per recorded round of the project, including
  `review_recorded` from `runs/log.jsonl`.
- `round wait-any` waits for one round that can be finalized or is ready for review and finalizes it.
  The default timeout is 40 minutes; on expiry it returns `heartbeat`, and `idle` when no round is
  active.
- `round kill-round` maps `--task`/`--round` or `--question` to the recorded job ID and runs the
  normal `kill`.

## Finalization

Finalization takes a per-job commit lock, copies `opencode.jsonl`, `opencode.stderr` and
`runner.log` into `runs/<stem>.*`, and then:

- for a task round, stages all changes and commits `wip <task> r<N>` with a
  `Chaos-Job: <job ID>` trailer. If the last commit already has that trailer and the worktree is
  dirty, it stops and asks for an inspection instead of committing again;
- for an explorer round, publishes the answer as described above.

The round state `runs/<stem>.state` is a single line: `running <pid> <created-unix> <project>` or
`done <exit-code> <seconds> <project>`. A round must be finalized before the next round of the same
task can start.

## Locks and limits

- `runs/.locks/admission` serializes launches so two clients cannot reserve the same round.
- Running rounds are counted per project; at `MAX_PARALLEL` a launch fails with `WAVE FULL`.
- An orphaned lock directory must be inspected and removed by hand.
