#!/usr/bin/env bash
# Controls for scripts/check-private.sh: each way it can fail must fail, for
# the reason named (exit 1 for a finding, 2 for a missing file), in a throwaway
# repository holding a copy of the script, so nothing else in the real
# checkout can make a control pass. Two of these passed silently once
# (2026-11-30): a new test file naming 10.0.0.1, unseen because it was not
# committed yet, and a misnamed file argument read as clean.
set -euo pipefail
src="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check-private.sh"
work="$(mktemp -d "${TMPDIR:-/tmp}/check-private-test-XXXXXX")"
trap 'rm -rf "$work"' EXIT
fail() { echo "check-private_test: $*" >&2; exit 1; }
repo="$work/repo"
mkdir -p "$repo/scripts" "$repo/sub" "$repo/docs/screenshots"
cp "$src" "$repo/scripts/check-private.sh"
git -C "$repo" init -q
printf 'ok\n' > "$repo/README.md"
git -C "$repo" add README.md scripts/check-private.sh
check="$repo/scripts/check-private.sh"
# want CODE TEXT CMD...: the command exits CODE and its output names TEXT.
want() {
  local code=$1 text=$2 got out
  shift 2
  set +e
  out=$("$@" 2>&1)
  got=$?
  set -e
  [ "$got" -eq "$code" ] || fail "$* gave exit $got, want $code: $out"
  case "$out" in *"$text"*) ;; *) fail "$* did not say \"$text\": $out" ;; esac
}

# The clean repository passes, so every failure below is the probe's.
want 0 "files clean" "$check"
# A real private address, and a home path, are refused; an example passes.
printf 'url = "http://10.0.0.1/x"\n' > "$work/addr.txt"
want 1 "10.0.0.1" "$check" "$work/addr.txt"
printf 'see /home/someone/x\n' > "$work/home.txt"
want 1 "/home/someone" "$check" "$work/home.txt"
printf 'url = "http://10.9.9.9/x"\n' > "$work/ok.txt"
want 0 "1 files clean" "$check" "$work/ok.txt"
# A relative name is read from the caller's folder, inside the repository too.
cp "$work/addr.txt" "$repo/sub/addr.txt"
# The inner shell reads its own arguments, so no path is ever parsed as code.
# shellcheck disable=SC2016
want 1 "10.0.0.1" bash -c 'cd "$1" && "$2" addr.txt' _ "$repo/sub" "$check"
# shellcheck disable=SC2016
want 1 "10.0.0.1" bash -c 'cd "$1" && "$2" addr.txt' _ "$work" "$check"
rm "$repo/sub/addr.txt"
# A path through a symlinked folder and .. is followed as the kernel does:
# link/../addr.txt is the file beside the link's target, not beside the link.
mkdir -p "$work/real/inner"
cp "$work/addr.txt" "$work/real/addr2.txt"
ln -s "$work/real/inner" "$work/link"
want 1 "10.0.0.1" "$check" "$work/link/../addr2.txt"
# A missing file is an error, never clean.
want 2 "no such file" "$check" "$work/no-such-file.txt"
# With no arguments, a new file not yet committed is checked too.
want 0 "files clean" "$check"
printf 'url = "http://10.0.0.1/x"\n' > "$repo/new.txt"
want 1 "10.0.0.1" "$check"
rm "$repo/new.txt"
# A screenshot named on the command line still gets the screenshot check.
printf 'RIFF\0\0\0\0WEBPdata 10.0.0.1' > "$repo/docs/screenshots/shot.webp"
want 1 "screenshot" "$check" "$repo/docs/screenshots/shot.webp"
echo "check-private_test: ok"
