#!/usr/bin/env bash
# Shared locks for integration and history writes.

chaos_acquire_lock() {
  local lock=$1 owner pid attempt
  mkdir -p "$(dirname "$lock")" || return 1
  owner=$lock/owner
  for attempt in 1 2 3 4; do
    if mkdir "$lock" 2>/dev/null; then
      printf '%s\n' "$$" > "$owner" || { rmdir "$lock" 2>/dev/null || true; return 1; }
      CHAOS_LOCK=$lock
      trap chaos_release_lock EXIT
      return 0
    fi
    for _ in {1..20}; do
      if [ ! -d "$lock" ] || [ -s "$owner" ]; then break; fi
      sleep 0.05
    done
    [ -d "$lock" ] || continue
    pid=$(cat "$owner" 2>/dev/null || true)
    if [[ ! $pid =~ ^[0-9]+$ ]]; then
      [ -d "$lock" ] || continue
      echo "lock reservation is incomplete: $lock" >&2; return 1
    fi
    if ! kill -0 "$pid" 2>/dev/null; then
      # Normal unlock removes the owner before the directory.
      [ "$(cat "$owner" 2>/dev/null || true)" = "$pid" ] || continue
      echo "stale lock owner $pid at $lock; inspect it manually before removing the lock" >&2; return 1
    fi
    for _ in {1..600}; do [ -d "$lock" ] || break; sleep 0.1; done
    [ ! -d "$lock" ] || { echo "lock is still held by pid $pid: $lock" >&2; return 1; }
  done
  return 1
}

chaos_release_lock() {
  [ -n "${CHAOS_LOCK:-}" ] || return 0
  local owner pid
  owner=$CHAOS_LOCK/owner
  pid=$(cat "$owner" 2>/dev/null || true)
  if [ "$pid" = "$$" ]; then rm -f "$owner"; rmdir "$CHAOS_LOCK" 2>/dev/null || true; fi
  CHAOS_LOCK=
}
