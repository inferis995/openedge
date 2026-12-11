# Releases, channels and verification

How OpenEdge is versioned, which image tag to run, how a release is cut, and
how to check that what you install is what this repository built.
Vulnerability handling and the Cyber Resilience Act procedure:
[SECURITY.md](../../SECURITY.md).

## Versions

OpenEdge follows [Semantic Versioning](https://semver.org): `MAJOR.MINOR.PATCH`.

- **MAJOR** — an upgrade needs action beyond pulling the new images (a
  removed API, a configuration that must change). CHANGELOG lists it under
  `Changed (action may be needed)`.
- **MINOR** — features; database migrations that run by themselves.
- **PATCH** — fixes only. Security fixes on an LTS line are patch releases.

The version comes from an **annotated git tag `vX.Y.Z`** on `master` (or on an
LTS branch, for a backport). `vX.Y.Z-rc.N` is a pre-release: built, signed,
published under its own tag only, never on a channel.

The build links it into every binary and the web UI
(`internal/version`, `-ldflags -X …`; `vite.config.ts` for the UI). Where to
read it:

| Where | How |
|---|---|
| Server | `GET /api/system/version` (any logged-in user), the `version` field of `GET /api/health/detailed`, `core-api --version` |
| CLI | `openedge version` (also asks the server it is logged in to), `openedge --version` |
| Web UI | Settings page, under the title: UI version · server version |
| Every service | the first log line: `[openedge] <binary> version 3.21.0 (abc1234def01)` |
| Edge box | driver-manager reports its build version in the heartbeat when `AGENT_VERSION` is not set to a real one |
| Images | label `org.opencontainers.image.version` |

A build that is not from a tag says so: `make` and the upgrade test use
`git describe` (`3.20.1-315-ga938095`), a plain `go build` or `docker build`
says `dev`. `"release": false` in `/api/system/version` marks both.

## Channels

Images are published to `ghcr.io/inferis995/openedge-<service>`
(`core-api`, `web-ui`, `driver-manager`, `engine-historian`, `driver-*`).
Each release adds these tags:

| Tag | Moves to | Use it for |
|---|---|---|
| `:X.Y.Z` | never moves | pinning an installation to an exact release (recommended in production) |
| `:X.Y` | the newest patch of that line | taking patches automatically |
| `:stable`, `:latest` | the newest release | cloud and installations that follow the monthly cadence |
| `:lts` | the newest release of the current LTS line | on-prem installations that update rarely |
| `:X.Y-lts` | the newest patch of LTS line `X.Y` | staying on one LTS line until its end |
| `:sha-<commit>` | never moves | tracing an image to its commit |

**stable** — a release roughly every month, from `master`. Security fixes
reach it as the next release, or as a patch release when they cannot wait
(SECURITY.md has the timelines). `:stable` and `:latest` only move forward: a
patch on an older line never pulls them back.

**lts** — every few `stable` releases, one is marked long-term support. Its
`X.Y` line then receives **security fixes (and fixes for data loss) for 12
months**, as patch releases, and nothing else. Meant for plants that qualify
an update before installing it and cannot do so monthly. `:lts` points at the
newest LTS line; a box that must stay on one line uses `:X.Y-lts`.

Edge boxes are pinned to the version of the server that generated their
installer (`DRIVER_IMAGE_TAG`, from the server's `OPENEDGE_VERSION`), so a
fleet does not drift when `:latest` moves.

### LTS lines

| Line | Released | Security fixes until |
|---|---|---|
| — | | |

(The first LTS release fills this table. A line leaves the table when its
12 months are over.)

## Cutting a release

1. **CHANGELOG.** Rename `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD`
   (append ` - LTS` for an LTS release) and add a new, empty `## [Unreleased]`
   above it. Commit it through a pull request like any change. The release
   workflow publishes that section as the release notes, and warns when it is
   missing.
2. **Green master.** CI on the commit to release must be green, the upgrade
   job included (it installs the previous release and upgrades it to this
   one: `test/upgrade/run.sh`).
3. **Tag it, annotated:**

   ```bash
   git checkout master && git pull
   git tag -a v3.21.0 -m "OpenEdge 3.21.0"
   git push origin v3.21.0
   ```

   For an **LTS** release, and for every patch on an LTS line, add a
   `Channel: lts` line to the tag message:

   ```bash
   git tag -a v3.24.0 -m "OpenEdge 3.24.0" -m "Channel: lts"
   ```

   A backport to an LTS line is tagged on that line's branch
   (`release/3.24`), with the same `Channel: lts` line.

4. **The workflow does the rest** (`.github/workflows/build.yml`, "Release"):
   builds every image for amd64 and arm64 with the version linked in, pushes
   the channel tags, signs each image, attaches its SBOM and provenance, and
   creates the GitHub release with the SBOMs and a signed checksum file.
   Re-running it for an existing tag: Actions → Release → Run workflow, with
   the tag.
5. **Fill the LTS table** above if this was an LTS release.

Do not move or delete a published tag. A wrong release is fixed by the next
patch release.

## What a release contains

| Artifact | Where |
|---|---|
| Images, every service, `linux/amd64` + `linux/arm64` | `ghcr.io/inferis995/openedge-<service>:X.Y.Z` |
| Keyless cosign signature, per image | the registry, next to the image |
| CycloneDX SBOM per image (syft), as a signed cosign attestation | the registry; and `sbom-image-<service>.cdx.json` on the GitHub release |
| SLSA build provenance per image | the registry and GitHub attestations |
| CycloneDX SBOM of the Go modules | `openedge-X.Y.Z-go-modules.cdx.json` on the GitHub release |
| CycloneDX SBOM of the npm packages shipped to the browser | `openedge-X.Y.Z-web-ui-npm.cdx.json` on the GitHub release |
| `SHA256SUMS` of the SBOMs, and its keyless signature | `SHA256SUMS`, `SHA256SUMS.sigstore.json` on the GitHub release |

## Verifying a release

Every signature is **keyless**: there is no OpenEdge public key to
distribute. The signing certificate is issued by Sigstore to the GitHub
Actions run, and says *which workflow, in which repository, at which tag*
produced the artifact. Verifying means checking that identity:

```bash
IDENTITY='^https://github\.com/inferis995/openedge/\.github/workflows/build\.yml@refs/tags/v'
ISSUER=https://token.actions.githubusercontent.com
IMG=ghcr.io/inferis995/openedge-core-api:3.21.0
```

**The image signature** ([cosign](https://docs.sigstore.dev/cosign/system_config/installation/) v3 or later: the release workflow signs with cosign 3):

```bash
cosign verify "$IMG" \
  --certificate-identity-regexp "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
```

**The SBOM attached to the image**, verified and extracted:

```bash
cosign verify-attestation "$IMG" --type cyclonedx \
  --certificate-identity-regexp "$IDENTITY" --certificate-oidc-issuer "$ISSUER" \
  | jq -r '.payload' | base64 -d | jq '.predicate' > core-api.cdx.json
```

**Build provenance** (GitHub CLI):

```bash
gh attestation verify "oci://$IMG" --repo inferis995/openedge
```

**The files on the GitHub release:**

```bash
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity-regexp "$IDENTITY" --certificate-oidc-issuer "$ISSUER"
sha256sum -c SHA256SUMS
```

Pin what you verified by digest: `cosign verify` prints it, and
`image: ghcr.io/inferis995/openedge-core-api@sha256:…` in a compose file
cannot change under you.

### Verifying images on an edge box

driver-manager can refuse any image that the release workflow did not sign —
the drivers it starts and the images an OTA update brings:

```bash
# in the edge box's .env
OPENEDGE_VERIFY_SIGNATURES=true
```

Before starting a container, it runs `cosign verify` (shipped in the
driver-manager image) on the image's **registry digest** with the identity
above, and remembers a digest that verified. An image that fails is not
started: the gateway shows `ERR_DRIVER_IMAGE_SIGNATURE`, an OTA update is
rejected and logged.

| Variable | Default | |
|---|---|---|
| `OPENEDGE_VERIFY_SIGNATURES` | `false` | `true` turns verification on |
| `OPENEDGE_SIGNATURE_IDENTITY_REGEXP` | this repository's `build.yml` at a `v*` tag | a fork that publishes its own images sets its own |
| `OPENEDGE_SIGNATURE_OIDC_ISSUER` | `https://token.actions.githubusercontent.com` | |
| `OPENEDGE_COSIGN_BIN` | `cosign` | |

It is **off by default**, for two reasons that hold for many installations:

- a server built with `make start` runs images it compiled itself
  (`industrial-driver-*:latest`). Nobody signed them, and with verification
  on they would all be refused;
- cosign checks the signature against the public Sigstore services (the
  Fulcio root and the Rekor transparency log). A box with no route to the
  internet cannot verify; such sites verify on the machine that imports the
  images instead, with the commands above.

## Upgrades

`test/upgrade/run.sh` runs on every pull request (CI job "Upgrade N-1 → N"):
it installs the previous release (the newest `vX.Y.Z` tag before the
change) on an empty database, fills it through its API, and starts the new
version on the same database. It fails when a login, an organization, a tag,
its history or the module settings do not read back; when a table loses rows
or a table or column disappears; when a restart changes the database; or when
a fresh install has a column the upgraded database does not (a change that
only reached `migrations/*.sql`, which never runs on an existing database).

Locally, as root (Postgres runs as the postgres user):

```bash
make upgrade-test
sudo env "PATH=$PATH" UPGRADE_FROM=v3.18.0 test/upgrade/run.sh   # from an older release
```

A deliberate removal is declared in the pull request that makes it, with
`UPGRADE_ALLOW_DROP` / `UPGRADE_ALLOW_SHRINK` in the CI job and a
`Changed (action may be needed)` entry in the CHANGELOG.

Updating an installation: `make update` (on-prem: snapshot, pull, restart,
health check; `scripts/update-onprem.sh`); edge boxes through OTA
(`.claude/skills/openedge-ops/SKILL.md`, "Release, aggiornamenti e
verifica").
