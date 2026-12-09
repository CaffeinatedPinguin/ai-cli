#!/usr/bin/env bash
# logrec.sh <task> <round> <filter> <verdict> <orchestrator_fixes> [claude_review_tokens] [model]
# verdict: accepted (only with orchestrator_fixes=0) | changes | rejected
# filter: pass | pass(<note>) | fail:<reasons> (a leading "FILTER: " is stripped)
# Requires runs/<task>.review.md and runs/<task>.r<N>.jsonl to exist.
# VARIANT env selects the recorded variant (default high).
set -uo pipefail
TOOLS=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
ORCH=${ORCH_DATA:?set ORCH_DATA to the orchestration data directory}
RUNS=$ORCH/runs
. "$TOOLS/scripts/_chaos.sh"
T=$1; N=$2; F=$3; V=$4; OF=${5:-}
CRT=${6:-null}; M=${7:-opencode-go/deepseek-v4.1-flash}
VAR=${VARIANT:-high}
case "$N" in ''|*[!0-9]*) echo "bad round '$N' (non-negative integer required)"; exit 2;; esac
case "$OF" in ''|*[!0-9]*) echo "bad orchestrator_fixes '$OF' (non-negative integer required)"; exit 2;; esac
case "$F" in "FILTER: "*) F=${F#"FILTER: "};; esac
if [[ $F =~ ^pass(\(.*\))?$ ]]; then :
elif [[ $F =~ ^fail:[[:space:]]*[^[:space:]] ]]; then :
else echo "filter must be 'pass' or 'fail:<reasons>' (copy the reasons from filter.sh)"; exit 2; fi
case "$V" in accepted|changes|rejected) ;; *) echo "bad verdict $V"; exit 2;; esac
if [ "$V" = accepted ] && [ "$OF" != 0 ]; then echo "accepted with orchestrator_fixes=$OF: use changes"; exit 2; fi
[ -f "$RUNS/$T.review.md" ] || { echo "missing $RUNS/$T.review.md"; exit 2; }
J=$RUNS/$T.r$N.jsonl; [ -f "$J" ] || { echo "missing $J"; exit 2; }
if [ -z "$CRT" ] || [ "$CRT" = null ]; then echo "note: claude_review_tokens not measured (null)" >&2; fi
SID=$(grep -o '"sessionID":"[^"]*"' "$J" | head -1 | cut -d'"' -f4)
t0=$(grep -o '"timestamp":[0-9]*' "$J" | head -1 | cut -d: -f2)
t1=$(grep -o '"timestamp":[0-9]*' "$J" | tail -1 | cut -d: -f2)
COST=$(grep -o '"cost":[0-9.e-]*' "$J" | cut -d: -f2 | awk '{s+=$1} END{printf "%.4f", s}')
TIN=$(grep -o '"input":[0-9]*' "$J" | cut -d: -f2 | awk '{s+=$1} END{print s+0}')
TOUT=$(grep -o '"output":[0-9]*' "$J" | cut -d: -f2 | awk '{s+=$1} END{print s+0}')
CR=$(grep -o '"read":[0-9]*' "$J" | cut -d: -f2 | awk '{s+=$1} END{print s+0}')
chaos_acquire_lock "$RUNS/.locks/history" || exit 3
if [ "${LOGREC_ALLOW_DUP:-0}" != 1 ] && [ -f "$RUNS/log.jsonl" ] &&
   grep -Fq "\"task\":\"$T\",\"round\":$N," "$RUNS/log.jsonl"; then
  echo "record for $T r$N exists; set LOGREC_ALLOW_DUP=1 to add another"; exit 2
fi
printf '{"ts":"%s","task":"%s","round":%s,"model":"%s","variant":"%s","session_id":"%s","duration_s":%s,"tokens_in":%s,"tokens_out":%s,"cache_read":%s,"cost_usd":%s,"filter":"%s","verdict":"%s","orchestrator_fixes":%s,"claude_review_tokens":%s}\n' \
  "$(date -Iseconds)" "$T" "$N" "$M" "$VAR" "$SID" $(( (${t1:-0}-${t0:-0})/1000 )) "$TIN" "$TOUT" "$CR" "$COST" "$F" "$V" "$OF" "$CRT" >> "$RUNS/log.jsonl" || exit 1
tail -1 "$RUNS/log.jsonl"
