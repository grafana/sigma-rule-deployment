#!/usr/bin/env bash
# Writes the files changed by a push to $GITHUB_OUTPUT as space-separated lists:
# added_files, modified_files and deleted_files.
#
# The diff runs from BEFORE_SHA (github.event.before) to HEAD. When BEFORE_SHA is
# empty, all zeros (new branch) or not in the clone (force push), it runs from the
# previous commit instead, or from the empty tree when HEAD is the first commit.
#
# Renames are reported as one deletion plus one addition, and copy detection is off,
# so copies are reported as additions.
set -euo pipefail

BEFORE_SHA="${BEFORE_SHA:-}"
GITHUB_OUTPUT="${GITHUB_OUTPUT:?GITHUB_OUTPUT must be set}"

base="$BEFORE_SHA"
if [[ -z "$base" || "$base" =~ ^0+$ ]]; then
  base=""
elif ! git cat-file -e "${base}^{commit}" 2>/dev/null; then
  echo "::warning::The previous commit ${base} is not available (was the branch force-pushed?), so changes are computed against the parent of HEAD"
  base=""
fi

if [[ -z "$base" ]]; then
  base=$(git rev-parse --verify --quiet HEAD^ || git hash-object -t tree /dev/null)
fi

# core.quotePath=false keeps non-ASCII file names unescaped.
list_files() {
  git -c core.quotePath=false diff --no-renames --name-only --diff-filter="$1" "$base" HEAD | paste -sd ' ' -
}

{
  echo "added_files=$(list_files A)"
  echo "modified_files=$(list_files M)"
  echo "deleted_files=$(list_files D)"
} >> "$GITHUB_OUTPUT"
