#!/bin/sh
set -eu

smoke_dir="$(mktemp -d)"
pid=''
cleanup() {
  if [ -n "$pid" ]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf "$smoke_dir"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

case $# in
  0)
    bin="$smoke_dir/lachesis"
    check="$smoke_dir/smokecheck"
    go build -o "$bin" ./cmd/lachesis
    go build -o "$check" ./scripts/smokecheck.go
    ;;
  2) bin=$1; check=$2 ;;
  *) echo 'usage: offline-smoke.sh [lachesis-binary smokecheck-binary]' >&2; exit 2 ;;
esac

mkdir "$smoke_dir/home" "$smoke_dir/tmp" "$smoke_dir/bin"
env -i HOME="$smoke_dir/home" TMPDIR="$smoke_dir/tmp" PATH="$smoke_dir/bin" \
  "$bin" serve --state-dir "$smoke_dir/SMOKE_SECRET_SENTINEL-state" --listen-port 0 \
  >"$smoke_dir/stdout" 2>"$smoke_dir/stderr" &
pid=$!

# Discover the listener owned by this process, including on minimal Linux guests.
listeners() {
  if command -v ss >/dev/null 2>&1; then
    ss -H -ltnp | awk -v owner="pid=$pid," 'index($0,owner) {print $4}'
  else
    lsof -nP -a -p "$pid" -iTCP -sTCP:LISTEN -Fn | sed -n 's/^n//p'
  fi
}
i=0
while :; do
  bound=$(listeners)
  if [ "$(printf '%s\n' "$bound" | sed '/^$/d' | wc -l)" -eq 1 ]; then
    case "$bound" in
      127.0.0.1:*) base_url="http://$bound"; break ;;
    esac
  fi
  kill -0 "$pid" 2>/dev/null || { echo 'service exited before listening' >&2; exit 1; }
  i=$((i+1)); [ "$i" -lt 50 ] || { echo 'loopback listener unavailable' >&2; exit 1; }
  sleep 0.1
done

env -i HOME="$smoke_dir/home" "$check" -offline "$base_url"
kill "$pid"; wait "$pid"; pid=''
if grep -Eiq 'SMOKE_SECRET_SENTINEL|access_token|refresh_token|id_token|authorization|cookie' \
    "$smoke_dir/stdout" "$smoke_dir/stderr"; then
  echo 'service output failed the redaction check' >&2
  exit 1
fi
echo 'Offline service journey passed'
