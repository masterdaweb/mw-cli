#!/usr/bin/env bash
# next-version.sh against throwaway repositories.
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/next-version.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
failed=0 n=0

repo() { # repo <tag>: a new repository whose first commit carries it
  n=$((n + 1))
  git init -q -b main "$work/$n" && cd "$work/$n"
  commit "first" cmd/main.go
  git tag -a "v$1" -m "v$1"
}
commit() { # commit <message> <file>
  mkdir -p "$(dirname "$2")" && echo "$RANDOM$RANDOM" >>"$2"
  git add -A && git commit -q -m "$1"
}
is() { # is <name> <expected>
  local got
  got=$("$script" 2>&1) || got="error"
  if [ "$got" = "$2" ]; then echo "ok   $1"; else echo "FAIL $1: want '$2', got '$got'"; failed=1; fi
}

repo 0.6.1; is "the released commit again resumes its version" 0.6.1
commit "fix: x" cmd/a.go; is "fix is a patch" 0.6.2
commit "feat(wallet): y" internal/b.go; is "feat wins over fix" 0.7.0
commit "docs: z" npm/README.md; is "a later docs commit does not lower it" 0.7.0
git checkout -q HEAD~2; git tag -a v0.7.0 main -m v0.7.0; is "an older commit, already released" ""

repo 0.6.1; commit "feat: pipeline" .github/workflows/x.yml; is "nothing shipped changed" ""
commit "fix: only a test" internal/a_test.go; is "only tests changed" ""
commit "chore: tidy" cmd/a.go; is "chore does not release" ""
commit "mw db: no prefix" cmd/a.go; is "an unknown prefix is a patch" 0.6.2
repo 0.6.1; commit "no colon at all" go.mod; is "no prefix is a patch" 0.6.2

repo 0.9.9; commit "feat!: x" cmd/a.go; is "breaking before 1.0 is a minor" 0.10.0
repo 1.2.3; commit "fix(api)!: x" cmd/a.go; is "breaking after 1.0 is a major" 2.0.0
repo 1.2.3; commit "$(printf 'refactor: x\n\nBREAKING CHANGE: y')" cmd/a.go; is "breaking in the body" 2.0.0

repo 0.9.0; git commit -q --allow-empty -m "fix: empty"; git tag v0.10.0; git tag v0.11.0-rc.1
commit "fix: x" cmd/a.go; is "0.10 is above 0.9; a pre-release is ignored" 0.10.1

repo 0.6.1; git checkout -q -b side; commit "feat: side" cmd/b.go
git checkout -q main; git merge -q --no-ff side -m "Merge pull request #1"; is "a merged branch counts its commits" 0.7.0

repo 0.6.1; commit "docs: x" README.md
FORCE_VERSION=1.0.0 is "forced" 1.0.0
FORCE_VERSION=v1.0.0 is "forced, with the v" 1.0.0
FORCE_VERSION=0.6.1 is "forced to the last one" error
FORCE_VERSION=0.5.9 is "forced below" error
FORCE_VERSION='1.0; id' is "forced to nonsense" error

exit $failed
