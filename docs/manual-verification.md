# Manual verification

Run these checks with disposable or designated test accounts. Do not record credentials,
account identifiers, email addresses, live usage figures, or raw responses.

1. Adopt four file-backed Codex stores and two file-backed Claude stores. Confirm one aggregate call returns six results.
2. Complete one API-driven browser onboarding without a file edit.
3. Prove Codex and Claude silent refresh preserves the original CLI store and CLI access.
4. Prove a running matching CLI causes `CREDENTIAL_STORE_BUSY` before a token call.
5. Interrupt after provider acceptance and before local file commit. Confirm the old credential still works.
6. Read labels and normalized headroom with provider-neutral JSON fields.

The current fixture status is Claude `available` and Codex `unavailable`; see
`testdata/evidence/provider-fixtures.json`. Fixture-dependent compatibility checks skip
when the corresponding fixture is unavailable. Real-response fixtures are useful
compatibility evidence. One maintainer may add a sanitized-real fixture when convenient; a
second-person approval is not required. An unavailable fixture is disclosed and does not
block release. Release notes should disclose when a provider has not been checked against
a real response.

Any credential loss, disclosure, inference request, misleading headroom, or failed CLI
access blocks release.

## Automated offline service journey

Pull requests and pushes to `main` build and exercise the Linux service on a
fresh CI runner. Run `./e2e/run ci` to repeat it on x86-64 Linux with Go and
`ss` or `lsof`. The journey starts `lachesis serve` on an ephemeral loopback
port with an empty registry, a disposable home and an empty executable search
path. It checks health, help discovery, the usage error and redaction, then
stops the service and removes its state.

On a submission client, set `ORG_E2E_RUNNER` to the absolute path of the
shared `org-e2e` script. Run `./e2e/run linux` to initialize its scaffold and
submit the same binaries and journey to a disposable Linux guest. The allocation owns the guest
and releases it after the run. Only the journey and its inputs are staged.

## Release Check A

`./scripts/release.sh` runs Check A on the two tagged candidate binaries, the
README from the tag, and the generated GitHub release notes before publishing.
It prints both candidate hashes and verifies them against `SHA256SUMS`. Check A
reads the Linux binary’s help and startup errors in an isolated environment,
compares the binaries’ embedded references, and checks public links without a
login. `--dry-run` runs the same candidate and README checks without GitHub CLI
access or generated notes. Both modes need public network access.

When Check A fails, read the surface, unresolved reference, and quoted passage in
the output. Fix the passage in the source and build from the corrected tag. The
repository owner alone may add an exception to `scripts/check-a-allowlist.txt`.
Each entry is a complete passage, one per line, exactly as printed inside the
quotes after decoding any escapes. For Markdown this is the original line, and
for structured help or errors it is the decoded string. The file starts empty.
The repository owner can also use `sha256:<64 hex characters>` for the exact
passage bytes, without a line ending for Markdown. Both forms apply to every
finding, including internal record IDs.

Check A matches whole words against the lowercase SHA-256 host inventory in
`scripts/check-a-private-hosts.txt`, which covers the listed hosts and devices.
For a host-name finding, use the full passage digest printed in the diagnostic
to keep the machine name out of the repository and logs.

On x86-64 Linux, run `./e2e/release-check-a.sh` to exercise the passing and
failing dry-run paths with local tags in a disposable clone of the current commit.
