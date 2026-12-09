# Verification log, 2026-12-08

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
