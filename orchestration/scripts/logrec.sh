#!/usr/bin/env bash
# logrec.sh <task> <round> <filter> <verdict> <orchestrator_fixes> [claude_review_tokens] [model]
# verdict: accepted (only with orchestrator_fixes=0) | changes | rejected
# filter: pass | pass(<note>) | fail:<reasons> (a leading "FILTER: " is stripped)
# Requires runs/<task>.review.md and runs/<task>.r<N>.jsonl to exist.
# VARIANT env selects the recorded variant (default high).
set -eu
: "${ORCH_DATA:?set ORCH_DATA to the orchestration data directory}"
exec "${CHAOS_BIN:-chaos}" internal-review "$@"
