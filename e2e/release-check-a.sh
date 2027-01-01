#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
git clone --quiet --shared --no-tags . "$scratch/repo"
cd "$scratch/repo"

pass_tag=v0.0.987601
fail_tag=v0.0.987602

git tag "$pass_tag"
./scripts/release.sh --dry-run "$pass_tag" >"$scratch/pass.log" 2>&1 || {
  cat "$scratch/pass.log"
  exit 1
}
cat "$scratch/pass.log"
grep -q '^Check A passed$' "$scratch/pass.log"
grep -q "^dry-run: would publish $pass_tag " "$scratch/pass.log"

printf '\n[Broken reference](docs/nonexistent-release-check-a.md)\n' >>README.md
git add README.md
git -c user.name='Release test' -c user.email='release-test@example.invalid' \
  commit --quiet -m 'Add a broken README reference for Check A'
git tag "$fail_tag"
if ./scripts/release.sh --dry-run "$fail_tag" >"$scratch/fail.log" 2>&1; then
  cat "$scratch/fail.log"
  echo 'expected Check A to reject the broken reference' >&2
  exit 1
fi
cat "$scratch/fail.log"
grep -q '^Check A README.md:.*docs/nonexistent-release-check-a.md' "$scratch/fail.log"
if grep -q '^dry-run: would publish' "$scratch/fail.log"; then
  echo 'failed candidate made it through Check A' >&2
  exit 1
fi
echo 'Release Check A journey passed'
