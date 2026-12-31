#!/usr/bin/env bash
# JoAT from start to end: builds the program from this checkout, then uses every main command on
# a small project in a temporary folder. It stops with an error if anything is not as expected.
# CI runs it on Linux, Windows and macOS. Needs Go and bash.
#   bash scripts/demo.sh
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
exe="$work/joat$(go env GOEXE)"
go build -o "$exe" ./cmd/joat
export JOAT_AUTHOR_NAME="Ada Example" JOAT_AUTHOR_EMAIL=ada@example.com
mkdir "$work/project"
cd "$work/project"

joat() { echo "\$ joat $*"; "$exe" "$@"; }
# expect TEXT COMMAND...: the command must succeed and print TEXT.
expect() {
  local text=$1 out
  shift
  echo "\$ joat $*"
  out=$("$exe" "$@" 2>&1) || { echo "$out"; echo "FAILED: joat $*"; exit 1; }
  echo "$out"
  grep -qF -- "$text" <<<"$out" || { echo "FAILED: no \"$text\" in the output"; exit 1; }
}
# refuse TEXT COMMAND...: the command must fail and print TEXT.
refuse() {
  local text=$1 out
  shift
  echo "\$ joat $*"
  if out=$("$exe" "$@" 2>&1); then echo "$out"; echo "FAILED: joat $* should not succeed"; exit 1; fi
  echo "$out"
  grep -qF -- "$text" <<<"$out" || { echo "FAILED: no \"$text\" in the output"; exit 1; }
}
holds() { grep -qxF -- "$2" "$1" || { echo "FAILED: no line \"$2\" in $1"; cat "$1"; exit 1; }; }

echo "== First commit"
joat init
printf 'one\ntwo\nthree\n' > list.txt
mkdir docs && echo "about this" > docs/about.txt
expect list.txt status
joat add .
joat commit -m "first"

echo "== Work on a branch, and on main"
joat checkout -b dev
printf 'one\ntwo\nthree\nfour\n' > list.txt
expect "+four" diff
joat add list.txt
joat commit -m "add four"
joat checkout main
holds list.txt three
printf 'ONE\ntwo\nthree\n' > list.txt
joat add list.txt
joat commit -m "shout"

echo "== Merge: different lines are combined"
joat merge dev
holds list.txt ONE
holds list.txt four

echo "== Merge: the same line is a conflict, which can be undone or resolved"
joat checkout dev
printf 'eins\ntwo\nthree\nfour\n' > list.txt
joat add list.txt
joat commit -m "in German"
joat checkout main
refuse conflict merge dev
grep -q '<<<<<<<' list.txt
joat merge --abort
holds list.txt ONE
refuse conflict merge dev
printf 'eins!\ntwo\nthree\nfour\n' > list.txt
joat add list.txt
joat commit
expect "in German" log --oneline

echo "== Remove a file"
joat rm docs/about.txt
test ! -e docs/about.txt
joat commit -m "no docs"

echo "== One file for all objects, and nothing is lost"
joat repack
test -z "$(find .joat/objects -type f)"
expect "no problems found" fsck
joat checkout dev
holds list.txt eins
test -e docs/about.txt

echo "== Damage is noticed"
pack=$(ls .joat/packs/*.pack)
chmod u+w "$pack"
byte=X
test "$(dd if="$pack" bs=1 skip=40 count=1 2>/dev/null | tr -d '\0')" != X || byte=Y # it must change
printf '%s' "$byte" | dd of="$pack" bs=1 seek=40 conv=notrunc 2>/dev/null
refuse "problem:" fsck
echo "== The demo is finished: everything was as expected"
