#!/usr/bin/env bash
# Offline end-to-end fixture. No real OpenCode, user hooks or project data.
set -euo pipefail
S=$(cd "$(dirname "$0")/../orchestration/scripts" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
export HOME="$tmp" GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.invalid
export ORCH_DATA="$tmp/data" CHAOS_TOOLS="${S%/scripts}" OPENCODE_BIN="$tmp/fake"
export COMMIT_MSG="test: merge"
unset GATE GATE_ACTOR GATE_FRESH BASE_REF_OVERRIDE CHAOS_STATE LOGREC_ALLOW_DUP
P=$ORCH_DATA/specs/demo
mkdir -p "$P/common" ai/agents/opencode ai-cli/agents/opencode
printf 'ROOT="%s"\nTEST_TIMEOUT=123\nMAX_PARALLEL=1\n' "$tmp" > "$P/common/project.env"
printf '%s\n' --- 'mode: primary' --- 'timeout 900 bash .task/test.sh' > ai/agents/opencode/worker.md
touch ai-cli/agents/opencode/worker-extra.md
printf 'echo ALL-OK\n' > "$P/common/test.sh"
printf '## Pliki dozwolone\n- new/**\n## Pliki zakazane\n- old/**\n' > "$P/t.v1.md"
cat > fake <<'EOF'
#!/usr/bin/env bash
set -eu
if [[ $* == *merge-t* ]]; then
  echo resolved > "old/a b"
  echo report > .task/report.md
  exit "${FAKE_EXIT:-0}"
fi
for i in {1..300}; do [ -f "$ORCH_DATA/hold" ] || break; sleep 0.1; done
mkdir -p .pnpm-store
echo cached > .pnpm-store/artifact
grep -q 'timeout 123 bash' .opencode/agents/worker.md
if [[ $* == *race*-r2* ]]; then
  echo ok > .task/report.md
elif [[ $* == *t-r2* ]]; then
  [[ $* == *"--session ses_fixture"* ]]
  [ ! -e .task/report.md ]
  grep -q widened .task/spec.md
else
  mkdir new
  git mv "old/a b" new/moved
  echo ok > .task/report.md
fi
echo '{"sessionID":"ses_fixture","type":"step_finish","part":{"tokens":{"input":10},"cost":0.2}}'
EOF
chmod +x fake
git init -q -b main app
cd app
mkdir old
echo base > 'old/a b'
git add .
git commit -qm base
reject() {
  local expected=$1; shift
  if "$@" > "$tmp/out" 2>&1 || ! grep -Fq "$expected" "$tmp/out"; then cat "$tmp/out"; echo "expected refusal: $expected"; exit 1; fi
}
touch stray
reject 'not clean' bash "$S/gate-int.sh" demo app "$PWD"
rm stray
bash "$S/gate-int.sh" demo app "$PWD"
if [ -n "${CHAOS_BIN:-}" ]; then
  cli() { "$CHAOS_BIN" round "$1" --project demo "${@:2}"; }
  reject 'no versioned spec' cli launch --repo app --task missing --round 1
  touch "$ORCH_DATA/hold"
  cli launch --repo app --task t --round 1
  reject 'WAVE FULL' cli launch --repo app --task other --round 1
  rm "$ORCH_DATA/hold"
  "$CHAOS_BIN" wait --state "$ORCH_DATA/runs/.chaos-state" --id "$(cat "$ORCH_DATA/runs/t.r1.chaos-id")" --timeout 20s | grep '"state":"completed"'
  # The worker exited but the task itself is still reserved.
  reject 'no versioned spec' cli launch --repo app --task other --round 1
  reject 'occupied' cli launch --repo app --task t --round 2
  cli wait-any --timeout 20s | grep '"state":"completed"'
  reject 'forbidden:old/a b' bash "$S/filter.sh" demo t app
  echo review > "$ORCH_DATA/runs/t.review.md"
  reject 'acceptance requires' bash "$S/logrec.sh" t 1 fail:bad accepted 0
  bash "$S/logrec.sh" t 1 'fail:"bad"' changes 0 | grep '"tokens_in":10'
  [ -z "$(git ls-tree -r --name-only task/t -- .pnpm-store)" ]
  printf '# widened\n## Pliki dozwolone\n- new/**\n- old/**\n## Pliki zakazane\n- other/**\n' > "$P/t.v2.md"
  echo invalid > "$P/t.v3.md"
  reject 'allowlist' cli launch --repo app --task t --round 2 --spec-version 3
  cmp "$P/t.v1.md" "$tmp/_wt/app-t/.task/spec.md"
  cli launch --repo app --task t --round 2 --spec-version 2
  reject 'different settings' cli launch --repo app --task t --round 2 --spec-version 1
  cli wait-any --timeout 20s | grep '"state":"completed"'
  cli doctor | grep -Fx '[]'
  reject 'no-report' bash "$S/filter.sh" demo t app
  wt="$tmp/_wt/app-t"
  echo ok > "$wt/.task/report.md"
  echo 'done 1 1 demo' > "$ORCH_DATA/runs/t.r2.state"
  reject 'round-failed-1' bash "$S/filter.sh" demo t app
  echo 'done 124 1 demo' > "$ORCH_DATA/runs/t.r2.state"
  reject 'round-timeout' bash "$S/filter.sh" demo t app --verify-failed
  echo 'done 1 1 demo' > "$ORCH_DATA/runs/t.r2.state"
  bash "$S/filter.sh" demo t app --verify-failed | grep -F 'pass(verified-exit-1)'
  echo late > "$wt/new/late"
  reject 'dirty-worktree' bash "$S/filter.sh" demo t app --verify-failed
  rm "$wt/new/late"
  reject 'run filter.sh' bash "$S/logrec.sh" t 2 'pass(verified-exit-1)' accepted 0
  bash "$S/filter.sh" demo t app --verify-failed | grep -F 'pass(verified-exit-1)'
  reject 'exact manual' bash "$S/logrec.sh" t 2 pass accepted 0
  bash "$S/logrec.sh" t 2 'pass(verified-exit-1)' accepted 0 | grep '"approved_head"'
  "$CHAOS_BIN" internal-approved demo app t.r2 | grep -Fx "$(git rev-parse task/t)"
  git worktree add -q --detach "$tmp/int" HEAD
  bash "$S/integrate.sh" demo t app "$tmp/int"
  [ "$(git -C "$tmp/int" rev-parse HEAD^{tree})" = "$(git rev-parse task/t^{tree})" ]
  git -C "$wt" commit -q --allow-empty -m late
  reject 'no matching reviewed commit' bash "$S/integrate.sh" demo t app "$PWD"
  # No session in the authoritative result must not start a fresh conversation.
  id=$(cat "$ORCH_DATA/runs/t.r2.chaos-id")
  sed -i 's/"session":"ses_fixture"/"session":""/' "$ORCH_DATA/runs/.chaos-state/$id/result.json"
  reject 'no confirmed session' cli launch --repo app --task t --round 3
  [ ! -e "$ORCH_DATA/runs/t.r3.state" ]
  git worktree remove "$tmp/_wt/app-t"
  git branch -D task/t
  # Only one of ten independent launchers may reserve the single slot.
  touch "$ORCH_DATA/hold"
  pids=()
  for i in {1..10}; do
    cp "$P/t.v1.md" "$P/race$i.v1.md"
    cli launch --repo app --task "race$i" --round 1 > "$tmp/start$i" 2>&1 &
    pids+=("$!")
  done
  successes=0
  for i in "${!pids[@]}"; do
    if wait "${pids[i]}"; then successes=$((successes+1))
    else grep -q 'WAVE FULL' "$tmp/start$((i+1))" || { cat "$tmp/start$((i+1))"; exit 1; }; fi
  done
  [ "$successes" -eq 1 ]
  rm "$ORCH_DATA/hold"
  cli wait-any --timeout 20s | grep '"state":"completed"'
  # A newer file alone cannot change a running task's scope.
  race=$(basename "$(find "$ORCH_DATA/runs" -name 'race*.r1.state' -print -quit)" .r1.state)
  echo review > "$ORCH_DATA/runs/$race.review.md"
  bash "$S/logrec.sh" "$race" 1 fail:scope changes 0
  cp "$P/t.v2.md" "$P/$race.v2.md"
  cli launch --repo app --task "$race" --round 2
  cli wait-any --timeout 20s | grep '"round":2' | grep '"state":"completed"'
  cmp "$P/t.v1.md" "$tmp/_wt/app-$race/.task/spec.md"
  cd "$tmp/_wt/app-$race"
  printf 'echo changed >> new/moved\necho ALL-OK\n' > "$tmp/_wt/app-$race/.task/gate.sh"
  reject 'worktree changed during test' bash .task/test.sh fast
  printf 'echo changed >> "%s/helper.cjs"\necho ALL-OK\n' "$P/common" > "$tmp/_wt/app-$race/.task/gate.sh"
  reject 'dependencies changed during test' bash .task/test.sh fast
  cd "$tmp/app"
fi
# Exercise standalone conflict resolution separately from the native rounds.
export ORCH_DATA="$tmp/standalone"
mkdir -p "$ORCH_DATA/specs/demo"
cp -R "$P/common" "$P/t.v1.md" "$ORCH_DATA/specs/demo/"
git switch -qc task/t
echo task > 'old/a b'
git commit -qam task
git switch -q main
echo main > 'old/a b'
git commit -qam main
before=$(git rev-parse HEAD)
mkdir .opencode
echo keep > .opencode/custom
reject 'existing .opencode' bash "$S/integrate.sh" demo t app "$PWD"
grep -q keep .opencode/custom
mv .opencode "$tmp/saved"
export FAKE_EXIT=124
reject 'conflict worker failed (124)' bash "$S/integrate.sh" demo t app "$PWD"
[ "$(git rev-parse HEAD)" = "$before" ]
git restore --source=HEAD --staged --worktree -- 'old/a b'
mv .task "$tmp/failed-task"
mv .opencode "$tmp/failed-profile"
export FAKE_EXIT=0
bash "$S/integrate.sh" demo t app "$PWD"
grep -q resolved 'old/a b'
bash "$S/gate-int.sh" demo app "$PWD"
echo "round fixture passed"
