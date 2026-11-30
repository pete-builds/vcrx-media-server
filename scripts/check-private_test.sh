#!/usr/bin/env bash
# Controls for scripts/check-private.sh: each way it can fail must fail.
# A clean report from a check that cannot fail proves nothing, and two of these
# did pass silently once (2026-11-30: a new test file named 10.0.0.1, unseen
# because it was not committed yet; and a misnamed file argument read as clean).
set -euo pipefail
repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
check="$repo/scripts/check-private.sh"
work="$(mktemp -d "${TMPDIR:-/tmp}/check-private-test-XXXXXX")"
probe="$repo/check-private-probe-$$.txt"
trap 'rm -rf "$work" "$probe"' EXIT
fail() { echo "check-private_test: $*" >&2; exit 1; }

# A real private address, and a home path, are refused.
printf 'url = "http://10.0.0.1/x"\n' > "$work/addr.txt"
if "$check" "$work/addr.txt" 2> /dev/null; then fail "passed a file holding 10.0.0.1"; fi
printf 'see /home/someone/x\n' > "$work/home.txt"
if "$check" "$work/home.txt" 2> /dev/null; then fail "passed a file holding a home path"; fi
# A documentation example passes.
printf 'url = "http://10.9.9.9/x"\n' > "$work/ok.txt"
"$check" "$work/ok.txt" > /dev/null 2>&1 || fail "refused the documentation example 10.9.9.9"
# A file named relative to where the script runs is found from there.
(cd "$work" && "$check" addr.txt 2> /dev/null) && fail "a relative name was not read from the caller's folder"
# A missing file is an error, never clean.
set +e
"$check" "$work/no-such-file.txt" > /dev/null 2>&1
code=$?
set -e
[ "$code" -eq 2 ] || fail "a missing file gave exit $code, want 2"
# With no arguments, a new file not yet committed is checked too.
printf 'url = "http://10.0.0.1/x"\n' > "$probe"
if (cd "$repo" && "$check" 2> /dev/null); then fail "a new, uncommitted file holding 10.0.0.1 was not checked"; fi
rm -f "$probe"
echo "check-private_test: ok"
