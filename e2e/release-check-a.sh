#!/bin/sh
# Release journey for Check A: run the ordinary release script in --dry-run on
# local tags in a disposable clone and check that only a candidate whose
# shipped text resolves reaches the publish step.
set -eu
cd "$(dirname "$0")/.."

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
git clone --quiet --shared --no-tags . "$scratch/repo"
cd "$scratch/repo"

# A dry run must never reach the GitHub CLI. Put a stand-in first on PATH that
# records any call.
mkdir "$scratch/bin"
cat >"$scratch/bin/gh" <<EOF
#!/bin/sh
echo "\$*" >>"$scratch/gh-called"
exit 1
EOF
chmod +x "$scratch/bin/gh"
PATH=$scratch/bin:$PATH

# commit_as_tester <message> <file>...
commit_as_tester() {
  message=$1
  shift
  git add "$@"
  git -c user.name='Release test' -c user.email='release-test@example.invalid' \
    commit --quiet -m "$message"
}

# release <tag> <log name>: tag HEAD and dry-run the release. Returns the
# script's exit status; the log is always shown.
release() {
  git tag "$1"
  status=0
  ./scripts/release.sh --dry-run "$1" >"$scratch/$2.log" 2>&1 || status=$?
  cat "$scratch/$2.log"
  return "$status"
}

expect_published() {
  release "$1" "$2" || {
    echo "expected $1 to pass Check A" >&2
    exit 1
  }
  grep -q '^Check A passed$' "$scratch/$2.log"
  grep -q "^dry-run: would publish $1 " "$scratch/$2.log"
}

expect_blocked() {
  if release "$1" "$2"; then
    echo "expected Check A to reject $1" >&2
    exit 1
  fi
  if grep -q -e '^Check A passed$' -e '^dry-run: would publish' "$scratch/$2.log"; then
    echo "failed candidate $1 made it through Check A" >&2
    exit 1
  fi
}

# 1. The current tree passes and reaches the publish step.
clean_commit=$(git rev-parse HEAD)
expect_published v0.0.987601 pass

# 2. Broken README references block the release and name their passages:
# a relative link and an absolute path that resolve nowhere in the tagged
# tree or package.
broken='[Broken reference](docs/nonexistent-release-check-a.md)'
absolute='State lives in /absolute/check-a/state.'
printf '\n%s\n%s\n' "$broken" "$absolute" >>README.md
commit_as_tester 'Add broken README references for Check A' README.md
expect_blocked v0.0.987602 broken-link
grep -q '^Check A README.md:.*docs/nonexistent-release-check-a.md' "$scratch/broken-link.log"
grep -q '^Check A README.md:.*"/absolute/check-a/state": path does not exist' "$scratch/broken-link.log"

# 3. Exact-passage allowlist entries clear those findings.
printf '%s\n%s\n' "$broken" "$absolute" >>scripts/check-a-allowlist.txt
commit_as_tester 'Allow the broken README references' scripts/check-a-allowlist.txt
expect_published v0.0.987603 allowed
grep -q '^Check A allowed README.md:.*docs/nonexistent-release-check-a.md' "$scratch/allowed.log"
grep -q '^Check A allowed README.md:.*"/absolute/check-a/state"' "$scratch/allowed.log"

# 4. An internal record ID in shipped text blocks the release even when its
# passage is allowlisted.
record='Tracked as wi_0badc0de.'
printf '%s\n' "$record" >>README.md
printf '%s\n' "$record" >>scripts/check-a-allowlist.txt
commit_as_tester 'Add an allowlisted internal record ID' README.md scripts/check-a-allowlist.txt
expect_blocked v0.0.987604 record-id
grep -q '^Check A README.md:.*"wi_0badc0de": internal record ID' "$scratch/record-id.log"

# 5. A standalone, mixed-case synthetic host name blocks release and stays out
# of the logs, even if the whole passage is allowlisted.
git show "$clean_commit:README.md" >README.md
git show "$clean_commit:scripts/check-a-allowlist.txt" >scripts/check-a-allowlist.txt
host_digest=$(printf '%s' 'zzlachesishost' | sha256sum)
printf '%s\n' "${host_digest%% *}" >>scripts/check-a-private-hosts.txt
host_passage='Synthetic host token: ZzLachesisHost.'
printf '\n%s\n' "$host_passage" >>README.md
printf '%s\n' "$host_passage" >>scripts/check-a-allowlist.txt
commit_as_tester 'Plant a standalone synthetic host token' README.md scripts/check-a-allowlist.txt scripts/check-a-private-hosts.txt
expect_blocked v0.0.987605 host-name
grep -q '^Check A README.md: internal host name at line .* (SHA-256 ' "$scratch/host-name.log"
if grep -qi 'zzlachesishost' "$scratch/host-name.log"; then
  echo 'Check A printed the synthetic host name' >&2
  exit 1
fi

# 6. A longer word containing the synthetic name passes with the same inventory.
git show "$clean_commit:README.md" >README.md
printf '\nSynthetic longer word: prezzlachesishostpost.\n' >>README.md
commit_as_tester 'Plant a longer word containing the synthetic token' README.md
expect_published v0.0.987606 host-substring

# 7. A candidate whose startup diagnostic carries the synthetic host name
# keeps that diagnostic's detail in the failure, with the name redacted. Make
# the no-argument usage error exit with the wrong status so Check A reports it.
sed -e 's/"The command must be serve\."/"The command must be serve on ZzLachesisHost."/' \
  -e '0,/os\.Exit(2)/s//os.Exit(3)/' cmd/lachesis/main.go >"$scratch/main.go"
cp "$scratch/main.go" cmd/lachesis/main.go
grep -q 'serve on ZzLachesisHost' cmd/lachesis/main.go
grep -q 'os.Exit(3)' cmd/lachesis/main.go
commit_as_tester 'Plant the synthetic token in a startup diagnostic' cmd/lachesis/main.go
expect_blocked v0.0.987607 host-diagnostic
grep -q 'expected a usage error for .*exit status 3: .*The command must be serve on \[redacted\]\.' "$scratch/host-diagnostic.log"
if grep -qi 'zzlachesishost' "$scratch/host-diagnostic.log"; then
  echo 'Check A printed the synthetic host name in a startup diagnostic' >&2
  exit 1
fi

if [ -e "$scratch/gh-called" ]; then
  echo 'dry run called the GitHub CLI:' >&2
  cat "$scratch/gh-called" >&2
  exit 1
fi
echo 'Release Check A journey passed'
