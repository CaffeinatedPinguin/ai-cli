# Verification log

## 2026-12-08

Results observed while developing the prototype. They describe one machine and one OpenCode
version; they are not a CI guarantee.

- Docker with Go 1.24 ran the tests and built binaries for Windows amd64 and Linux amd64.
- On Windows, the new binary ran two parallel OpenCode 2.4.4 rounds in separate test directories.
  `wait-any` returned the earlier finished round, and continuing the first session correctly
  reproduced text from the previous message.
- On Windows, two simultaneous calls with the same `--key` were checked, including a repeat with an
  identical prompt and a refusal for a changed prompt. A missing OpenCode file was used as a
  controlled error.
- The tests ran in ordinary directories. A full round wave in worktrees, a real Debian host and an
  interrupted SSH connection remain to be verified.

## 2026-12-09

- On native Windows with Git Bash and in a Debian container, a fixture OpenCode worker exercised
  parallel worktrees, `wait-any`, targeted cancellation, feedback in the recorded session and
  explorer answer publication. The bundled filter, integration gate and log audit passed.
- All bundled shell scripts passed `bash -n`. The delegation skill passed the skill validator.
- The packaged workflow was exercised with a fixture. A live end-to-end round on a Debian host
  and recovery after disconnecting SSH remain to be verified.

## 2026-12-13

- The local Go 1.25 Bookworm container passed `bash scripts/ci.sh` and `go test -timeout 2m ./...`.
  The offline fixture covered session continuation, a missing session, a stale report, a rename
  out of a forbidden directory, JSON review records and ten launchers competing for one slot.
- Docker built both amd64 binaries. The cross-compiled Go test binary passed on native Windows.
  Git Bash and Linux both ran the integration fixture with an untracked file, an existing
  configuration directory, a conflict path containing a space and a simulated worker timeout.
- The worker was a local fixture. No live model, provider outage or SSH disconnect was tested.

### Round admission and review checks

- The Linux fixture confirmed that a finished job frees capacity before finalization while
  another round of the same task remains blocked. It checked explicit spec upgrades, invalid
  versions, a pinned resume, pnpm store exclusion and fresh verification of a simulated failed state.
- The fixture integrated the reviewed commit and then rejected a later commit on the same branch.
  Separate worktree and gate dependency mutations produced distinct diagnostics.
- The Windows Go test executable and the Git Bash integration fixture passed. The Linux container
  ran the full worker fixture. No live VPS, provider or overloaded host was involved.
