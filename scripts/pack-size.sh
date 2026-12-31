#!/bin/sh
# How much space packs save on a real history (ADR 0038): every commit of a Git repository is
# committed again with joat, and with git for comparison. Run it inside the Go image:
#   docker run --rm --tmpfs /tmp:exec -v <joat>:/src:ro -v <a git repository>:/repo:ro golang:1.27 sh /src/scripts/pack-size.sh
set -e
export JOAT_AUTHOR_NAME=Size JOAT_AUTHOR_EMAIL=size@example.com
export GIT_AUTHOR_NAME=Size GIT_AUTHOR_EMAIL=size@example.com GIT_COMMITTER_NAME=Size GIT_COMMITTER_EMAIL=size@example.com
git config --global --add safe.directory '*'
cd /src && go build -buildvcs=false -o /tmp/joat ./cmd/joat
mkdir -p /tmp/p && cd /tmp/p
/tmp/joat init >/dev/null
git init -q
printf '.joat/\n' > .git/info/exclude
n=0
for c in $(git -C /repo rev-list --reverse "${REV:-HEAD}"); do
  # A fresh copy of the commit; without the index, joat forgets deleted files.
  find . -mindepth 1 -maxdepth 1 ! -name .git ! -name .joat -exec rm -rf {} +
  git -C /repo archive "$c" | tar x
  rm -f .joat/index
  /tmp/joat add . >/dev/null
  /tmp/joat commit -m "$c" >/dev/null 2>&1 || continue # nothing changed
  git add -A -f -- . ':!.joat'
  git commit -q --allow-empty -m "$c"
  n=$((n+1))
done
# show NAME FOLDER...: bytes in files, and in blocks of 4 KiB
show() {
  name=$1; shift
  find "$@" -type f -printf '%s\n' | awk -v n="$name" '{f++; b+=$1; k+=int(($1+4095)/4096)*4} END {printf "%-22s %6d files %9.1f KiB %9d KiB in blocks\n", n, f, b/1024, k}'
}
echo "$n commits, $(git ls-files | wc -l) files in the last one"
show 'joat, loose' .joat/objects
show 'git, loose' .git/objects
s=$(date +%s%N); /tmp/joat repack; echo "joat repack: $(( ($(date +%s%N) - s) / 1000000 )) ms"
show 'joat, packed' .joat/packs
git repack -a -d -q
show 'git, packed' .git/objects/pack
/tmp/joat fsck
