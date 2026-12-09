#!/usr/bin/env bash
# log-audit.sh: report worker rounds without a record and duplicate records in runs/log.jsonl.
# Prints "MISSING <task> r<N>" and "DUP <task> r<N>" lines; last line is "LOG-AUDIT: ok" (exit 0)
# or "LOG-AUDIT: missing <n> dup <m>" (exit 1). No arguments.
set -uo pipefail
ORCH=${ORCH_DATA:?set ORCH_DATA to the orchestration data directory}
RUNS=$ORCH/runs
LOG=$RUNS/log.jsonl
MISSING=0; DUP=0

for f in "$RUNS"/*.jsonl; do
  [ -f "$f" ] || continue
  b=$(basename "$f")
  case "$b" in explore-*|merge-*) continue;; esac
  parsed=$(printf '%s\n' "$b" | sed -nE 's/^(.+)\.r([0-9]+)\.jsonl$/\1 \2/p')
  [ -n "$parsed" ] || continue
  task=${parsed% *}; n=${parsed##* }
  if [ -f "$LOG" ] && grep -Fq "\"task\":\"$task\",\"round\":$n," "$LOG"; then
    continue
  fi
  echo "MISSING $task r$n"
  MISSING=$((MISSING + 1))
done

if [ -f "$LOG" ]; then
  dups=$(sed -nE 's/.*"task":"([^"]*)","round":([0-9]+),.*/\1 \2/p' "$LOG" | sort | uniq -c | awk '$1 > 1 {print $2" r"$3}')
  if [ -n "$dups" ]; then
    while IFS= read -r d; do
      echo "DUP $d"
      DUP=$((DUP + 1))
    done <<< "$dups"
  fi
fi

if [ $((MISSING + DUP)) -eq 0 ]; then
  echo "LOG-AUDIT: ok"
  exit 0
fi
echo "LOG-AUDIT: missing $MISSING dup $DUP"
exit 1
