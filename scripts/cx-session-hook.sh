#!/bin/sh
# Optional session-start hint. Discovery is read-only, even below the root.
cx_bin=${CX_BIN:-cx}
command -v "$cx_bin" >/dev/null 2>&1 || exit 0
status=$("$cx_bin" --for-agents 2>/dev/null) || exit 0
case "$status" in
    '{"version":'*'"index":'*) printf '%s\n' "$status" ;;
    *) printf '%s\n' 'Cortex needs an update. Check cx --version or set CX_BIN to the current executable.' ;;
esac
