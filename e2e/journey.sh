#!/bin/sh
set -eu
cd "${ORG_E2E_INPUTS:?}"
exec sh ./offline-smoke.sh "$PWD/lachesis" "$PWD/smokecheck"
