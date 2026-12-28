#!/usr/bin/env bash
# Prints the version HEAD should be released as (1.2.3), or nothing when there
# is nothing to release. Reads only git: the commits since the last vX.Y.Z tag
# that touch what users receive (SHIPPED), by their Conventional Commits prefix.
#
#   feat:                                          minor
#   fix: perf: revert:                             patch
#   feat!: / BREAKING CHANGE:                      major (minor while 0.x)
#   docs: test: ci: chore: build: refactor: style: no release
#   any other subject                              patch, so no change to the
#                                                  CLI is left out in silence
#
# FORCE_VERSION=1.0.0 picks the version instead; it must be above the last one.
set -euo pipefail

SHIPPED=(cmd internal npm go.mod go.sum Dockerfile ':(exclude)*_test.go')

fail() { echo "next-version: $*" >&2; exit 1; }

last=$(git tag -l 'v*' --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -n 1 || true)
[ -n "$last" ] || fail "no vX.Y.Z tag found (is the clone shallow?)"
IFS=. read -r major minor patch <<<"${last#v}"

head=$(git rev-parse HEAD)
tagged=$(git rev-parse "$last^{commit}")

# A run repeated on the released commit goes on with that same version.
if [ "$head" = "$tagged" ]; then
  echo "${last#v}"
  exit 0
fi
# A run repeated on an older commit: a later release already has it.
if git merge-base --is-ancestor "$head" "$tagged"; then
  exit 0
fi

if [ -n "${FORCE_VERSION:-}" ]; then
  want=${FORCE_VERSION#v}
  [[ $want =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || fail "'$FORCE_VERSION' is not X.Y.Z"
  newest=$(printf '%s\n%s\n' "${last#v}" "$want" | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)
  [ "$want" != "${last#v}" ] && [ "$newest" = "$want" ] || fail "$want is not above $last"
  echo "$want"
  exit 0
fi

prefix='^([A-Za-z]+)(\([^)]*\))?(!)?:'
level=0 # 0 nothing, 1 patch, 2 minor, 3 major
for commit in $(git rev-list --no-merges --full-history "$last..HEAD" -- "${SHIPPED[@]}"); do
  subject=$(git log -1 --format=%s "$commit")
  body=$(git log -1 --format=%b "$commit")
  type='' bang=''
  if [[ $subject =~ $prefix ]]; then
    type=$(printf '%s' "${BASH_REMATCH[1]}" | tr '[:upper:]' '[:lower:]')
    bang=${BASH_REMATCH[3]:-}
  fi
  case $type in
    feat) this=2 ;;
    docs | test | tests | ci | chore | build | refactor | style) this=0 ;;
    *) this=1 ;;
  esac
  if [ -n "$bang" ] || grep -qE '^BREAKING[ -]CHANGE:' <<<"$body"; then this=3; fi
  if [ "$this" -gt "$level" ]; then level=$this; fi
done

# Before 1.0.0 a breaking change is a minor; 1.0.0 itself is somebody's decision.
if [ "$level" = 3 ] && [ "$major" = 0 ]; then level=2; fi

case $level in
  0) ;;
  1) echo "$major.$minor.$((patch + 1))" ;;
  2) echo "$major.$((minor + 1)).0" ;;
  3) echo "$((major + 1)).0.0" ;;
esac
