# Quill

Cut a release from a dropdown.

Pick **Release** or **Release Candidate**, pick **patch**, **minor** or **major**, and press the button.
Quill works out the version from your tag list, refuses to release off the wrong branch, proves the thing builds before it commits to a number, tags it, publishes it, and takes the tag back if any of that fails.

```yaml
- uses: TheOutdoorProgrammer/quill@v1
  with:
    bump: ${{ inputs.bump }}
    scope: ${{ inputs.scope }}
    publish: goreleaser
```

It publishes through [GoReleaser](https://goreleaser.com), through [Fledge](https://github.com/TheOutdoorProgrammer/fledge) for iOS builds, through Docker to any registry, through any combination of the three, or through none of them.

## What it actually does

```mermaid
graph TD
  A[dropdown] --> B[plan]
  B --> C[dry run]
  C --> D[tag and push]
  D --> E[goreleaser]
  E --> F[fledge]
  F --> G[docker]
  G --> H[move v1 alias]
  D -.on failure.-> I[untag]
  G -.on failure.-> I
```

Everything above `tag and push` is side-effect free.
The branch guard, the version arithmetic, and the full cross-build all happen before a tag exists, because a tag cut for a release that then fails to build burns that version number forever.

## Use it

The dropdowns have to live in your repository, not here.
GitHub requires `workflow_dispatch` inputs to be declared in the workflow file that is dispatched, so there is no way to ship them from an action.
That block is the only boilerplate quill cannot take off your hands.

```yaml
name: release

on:
  workflow_dispatch:
    inputs:
      scope:
        description: What to cut
        type: choice
        default: Release
        options: [Release, Release Candidate]
      bump:
        description: Which part of the version to bump
        type: choice
        default: patch
        options: [patch, minor, major]

permissions:
  contents: read

jobs:
  release:
    runs-on: ubuntu-latest
    permissions:
      contents: write
    steps:
      - uses: actions/checkout@v5
        with:
          fetch-depth: 0

      - uses: TheOutdoorProgrammer/quill@v1
        with:
          bump: ${{ inputs.bump }}
          scope: ${{ inputs.scope }}
          publish: goreleaser
```

`fetch-depth: 0` is not optional.
The default checkout is depth 1 and carries no tag history, so the next version would restart at the beginning and clobber your real version line.
Quill detects a shallow checkout and refuses rather than guessing.

### Pull requests

Point the same action at a pull request with `dry-run` and you get the full cross-build with nothing published and no tag cut.
A break that only shows up on `windows/arm64` is invisible to `go test` on whichever runner you happen to use, so it is worth doing on every change.

```yaml
on: pull_request

jobs:
  snapshot:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v5
        with:
          fetch-depth: 0
      - uses: TheOutdoorProgrammer/quill@v1
        with:
          dry-run: "true"
          publish: goreleaser
```

`dry-run` also drops the branch guard, because a pull request never runs on your release branch.

### Cross-runner releases

A composite action cannot change runners between its steps.
If part of the build needs macOS but Docker needs Linux, keep the platform-specific build in the caller, stage its output, and call Quill's reusable release workflow for the publishers.

```yaml
name: release

on:
  workflow_dispatch:
    inputs:
      scope:
        description: What to cut
        type: choice
        default: Release
        options: [Release, Release Candidate]
      bump:
        description: Which part of the version to bump
        type: choice
        default: patch
        options: [patch, minor, major]
      dry-run:
        description: Build and sign, publish nothing, cut no tag
        type: boolean
        default: false

permissions:
  contents: read

jobs:
  ios:
    runs-on: macos-26
    steps:
      - uses: actions/checkout@v5

      # Your signing, archive and export steps stay here.
      - run: ./scripts/build-ios.sh

      - id: stage
        uses: TheOutdoorProgrammer/quill/stage@v1
        with:
          path: build/MyApp.ipa

    outputs:
      artifact-name: ${{ steps.stage.outputs.artifact-name }}

  release:
    needs: ios
    uses: TheOutdoorProgrammer/quill/.github/workflows/staged-release.yml@v1
    with:
      artifact-name: ${{ needs.ios.outputs.artifact-name }}
      fledge-ipa: MyApp.ipa
      bump: ${{ inputs.bump }}
      scope: ${{ inputs.scope }}
      dry-run: ${{ inputs.dry-run }}
      publish: goreleaser,fledge,docker
      docker-images: us-east1-docker.pkg.dev/my-project/releases/myapp
      docker-registry: us-east1-docker.pkg.dev
      gcp-workload-identity-provider: ${{ vars.GCP_WIF_PROVIDER }}
      gcp-service-account: ${{ vars.GCP_RELEASER_SA }}
    secrets:
      fledge-server: ${{ secrets.FLEDGE_URL }}
    permissions:
      contents: write
      id-token: write
```

`quill/stage` is only an artifact handoff.
It does not own Xcode, signing, provisioning, or any other repository-specific build logic.
The reusable workflow downloads that artifact onto an Ubuntu runner and then invokes the same Quill composite action documented everywhere else on this page.

Set `go-version` to install Go on the publisher runner before Quill runs. Omit it to use the runner's existing toolchain.

The GCP inputs are optional and must be supplied together.

The staged workflow also accepts `source-sha`, an optional full lowercase commit SHA. It checks out that commit and verifies HEAD before any publisher runs. This lets a trusted workflow dispatched on `main` build an earlier merged commit while retaining its existing workload identity. The caller must check that the requested source belongs to its release branch and build staged artifacts from that same commit. Docker's revision label and `COMMIT` build argument use the verified source. Leaving the input empty preserves the existing checkout behavior.
When they are present, Quill uses GitHub OIDC to impersonate the service account and passes its short-lived access token to Docker with the Artifact Registry OAuth username.
The called job needs `id-token: write`, and the service account needs permission to write to the selected registry.
No service-account key or registry password is stored in GitHub.

Existing callers do not need to change.
Without the GCP inputs, the workflow still defaults to `github.actor` and `github.token` for GHCR.
An explicit `docker-username` and `docker-password` secret still take precedence, so Docker Hub and other registry setups keep their current behavior.
GHCR callers should grant `packages: write`; the GCP example does not need that permission.

That means GoReleaser, Fledge and Docker still share one release transaction and run in Quill's normal fixed order.
In particular, GoReleaser's `dist/` tree is still on disk when Docker runs, so an image can package the exact binary GoReleaser built instead of compiling it again:

```dockerfile
ARG TARGETARCH
COPY dist/myapp_linux_${TARGETARCH}_*/myapp /usr/local/bin/myapp
```

Use the staged workflow whenever selected publishers cannot all run on the platform-specific build runner.
For an ordinary single-runner release, keep using `TheOutdoorProgrammer/quill@v1` directly.
[`adr/0006`](adr/0006-stage-platform-specific-builds.md) records why the two interfaces share the same publisher implementation rather than becoming two release systems.

### Persistent Apple signing

`quill/apple-signing` is an optional third action for iOS jobs on ephemeral macOS runners.
It imports one persistent Apple Distribution identity, creates or reuses Ad Hoc provisioning profiles bound to that certificate and the current enabled-device set, and installs the profiles for Xcode.
It never runs `xcodebuild`, archives an application, exports an IPA, or publishes anything.

Pin this action to a full commit SHA because it receives signing and App Store Connect credentials:

```yaml
- id: signing
  uses: TheOutdoorProgrammer/quill/apple-signing@<full-commit-sha>
  with:
    p12-file-base64: ${{ secrets.APPSTORE_CERTIFICATES_FILE_BASE64 }}
    p12-password: ${{ secrets.APPSTORE_CERTIFICATES_PASSWORD }}
    issuer-id: ${{ secrets.ASC_ISSUER_ID }}
    api-key-id: ${{ secrets.ASC_KEY_ID }}
    api-private-key: ${{ secrets.ASC_KEY_P8 }}
    bundle-identifiers: com.example.MyApp

- name: Archive
  env:
    PROFILE_NAME: ${{ steps.signing.outputs.profile-name }}
    SIGNING_KEYCHAIN: ${{ steps.signing.outputs.keychain }}
    SIGNING_KEYCHAIN_PASSWORD: ${{ steps.signing.outputs.keychain-password }}
  run: |
    security unlock-keychain -p "$SIGNING_KEYCHAIN_PASSWORD" "$SIGNING_KEYCHAIN"
    security default-keychain -d user -s "$SIGNING_KEYCHAIN"
    xcodebuild archive \
      CODE_SIGN_STYLE=Manual \
      CODE_SIGN_IDENTITY="Apple Distribution" \
      PROVISIONING_PROFILE_SPECIFIER="$PROFILE_NAME"
```

Pass multiple bundle identifiers separated by commas, whitespace, or newlines.
The `profiles` output is a JSON object keyed by bundle identifier; `profile-name` and `profile-uuid` are also populated when exactly one identifier was requested.

The PKCS#12 must contain the same certificate that App Store Connect exposes to the API key and its private key.
The action carries Apple's WWDR G3 intermediate at its published fingerprint and imports it into the temporary keychain before validating the certificate chain.
At least one enabled iOS device must exist because an Ad Hoc profile without devices is unusable.
The action verifies that the imported certificate has a usable private key without printing the certificate subject or team identifier.
It resolves the current macOS account's home directory before using Keychain because launch daemon runners can inherit another account's `HOME`, which makes a correctly paired identity appear invalid.
Unlock the temporary keychain immediately before `xcodebuild` when it runs in a later workflow step.
Launch daemon runners do not reliably carry the composite action's unlocked Keychain state across that boundary.
Set it as the user-domain default in the same step because `security cms` needs a default keychain while decoding an embedded provisioning profile.

[`adr/0008`](adr/0008-share-persistent-apple-signing-setup.md) records why this is a sibling action rather than copied application code or hidden behavior inside `quill/stage`.

## Publishers

`publish` is a set, not a choice.
**Name any combination of the three**, and they all run against one version and one tag.
There is no list of blessed pairings: `goreleaser`, `docker, fledge`, and `goreleaser, fledge, docker` are all valid, as is `none`.

| Name it | What it adds |
| --- | --- |
| `goreleaser` | GoReleaser builds, publishes, and writes its own GitHub release |
| `fledge` | The iOS archive goes to a Fledge server |
| `docker` | A multi-platform image is built and pushed to a registry |
| `none` | Nothing beyond the tag |

Whatever you name, quill always cuts the tag, and writes a GitHub release itself unless GoReleaser is doing it.

**What you cannot choose is the order.**
The run summary shows the planned publisher sequence. Use the run log to see which publishers started.
GoReleaser goes first because it produces the release the others might reference, Docker last because an image is the artefact most likely to consume one.
[`adr/0005`](adr/0005-publishers-run-in-a-fixed-order.md) has the reasoning, including why a caller-chosen order was built and then removed.

A typo is refused rather than silently publishing nothing.

### GoReleaser

Nothing to configure beyond your existing `.goreleaser.yaml`.
Quill runs `release --snapshot --clean --skip=publish` before tagging and `release --clean` after, and pins `GORELEASER_CURRENT_TAG`, because `git describe` picks the wrong tag when a release and its candidate sit on the same commit.

Credentials reach it through `env`:

```yaml
- uses: TheOutdoorProgrammer/quill@v1
  with:
    publish: goreleaser
    env: |
      FURY_TOKEN=${{ secrets.FURY_TOKEN }}
```

Values are written straight into the job environment.
They never appear in the log, in the run summary, or in the process list.

### Homebrew taps

Publishing a cask writes to a second repository, which the job's own token cannot reach.
Give quill a GitHub App and it mints a token scoped to that one repository, good for an hour, instead of a personal access token that lives in settings until somebody rotates it:

```yaml
- uses: TheOutdoorProgrammer/quill@v1
  with:
    publish: goreleaser
    tap-app-id: ${{ secrets.TAP_APP_ID }}
    tap-private-key: ${{ secrets.TAP_APP_PRIVATE_KEY }}
```

That exports `HOMEBREW_TAP_GITHUB_TOKEN`, which is the variable a `homebrew_casks` block already expects.
Set `tap-owner` when the tap lives under a different GitHub owner than the calling repository, and set `tap-repository` if your tap is not called `homebrew-tap`.

### Docker

Quill does the whole thing: Buildx, the registry login, the tags, and a multi-platform build and push.

```yaml
- uses: TheOutdoorProgrammer/quill@v1
  with:
    publish: docker
```

That defaults to `ghcr.io/<this repository>`, lowercased, built for `linux/amd64` and `linux/arm64`, authenticated with the job's own token, cached in the Actions cache.
`VERSION` and `COMMIT` are passed as build arguments, so a Dockerfile can stamp them without the workflow knowing the version.

Tags come out as `1.2.3`, `1.2`, `1`, `latest`, and `production`:

| Cutting | Tags pushed |
| --- | --- |
| `v1.2.3` | `1.2.3`, `1.2`, `1`, `latest`, `production` |
| `v1.3.0-rc.1` | `1.3.0-rc.1` |

**A release candidate takes neither `latest` nor `production`**, and never takes the major or minor tags either.
That matters more than it looks: an unguarded `latest` means `docker pull` with no tag hands people a candidate, and an unguarded `production` deploys one.

`production` exists so a deployment can resolve a tag instead of a pinned digest.
Point an image data source or a manifest at `production`, and cutting a release is what promotes it, with no digest to copy by hand.
Rolling back is re-pointing that tag at the previous digest rather than editing infrastructure code.

Setting `docker-tags` replaces the whole default spec, `production` included.
A repository whose image should never auto-deploy should set it.

The version is passed to the tagger explicitly rather than read off the ref, because quill has not created the tag yet when the image is built.
For the same reason, do not reach for `github.ref_name` in a build argument: the workflow runs on your default branch, so it is not the version.

Override anything you need to:

```yaml
- uses: TheOutdoorProgrammer/quill@v1
  with:
    publish: docker
    docker-images: docker.io/myorg/myapp
    docker-registry: docker.io
    docker-username: ${{ secrets.DOCKERHUB_USERNAME }}
    docker-password: ${{ secrets.DOCKERHUB_TOKEN }}
    docker-platforms: linux/amd64
    docker-file: build/Dockerfile
    docker-build-args: |
      GO_VERSION=1.26
```

Before tagging, quill builds the image without pushing, so a broken Dockerfile does not burn a version number.
That is close to free rather than double the work, because the check populates the cache the pushing build then reads.
Turn it off with `docker-dry-run: "false"`.

Pushing to `ghcr.io` needs `packages: write` on the job, alongside `contents: write`.

An `sboms:` block makes GoReleaser shell out to `syft`, which it does not install.
Quill reads your config and installs it when the block is there, so there is nothing to switch on and nothing to remember.

### Signing and provenance

Off by default, because each one costs build time or a permission the job may not have, and an image nobody verifies gains nothing from being signed.
Turn on what you actually check:

```yaml
- uses: TheOutdoorProgrammer/quill@v1
  with:
    publish: docker
    docker-sbom: "true"
    docker-provenance: mode=max
    docker-sign: "true"
    docker-attest: "true"
    attest-paths: dist/*
```

| Input | What it does | What the job needs |
| --- | --- | --- |
| `docker-sbom` | BuildKit attaches a bill of materials to the image | |
| `docker-provenance` | BuildKit provenance, as `false`, `true` or `mode=max` | |
| `docker-sign` | Signs the pushed digest with cosign, keylessly | `id-token: write` |
| `docker-attest` | Signed GitHub build provenance, pushed to the registry | `attestations: write`, `packages: write` |
| `attest-paths` | Build provenance for files a publisher produced, as a path or glob | `attestations: write` |

Every tag resolves to one digest, so the image is signed once by digest and all its tags are covered.
`attest-paths` runs after every publisher, so it can name artefacts GoReleaser wrote, and none of it runs on a dry run because nothing was published.

Attestation is recorded before signing, so a failure leaves an unsigned image rather than a signed one whose provenance nobody wrote down.

### Fledge

Every Fledge input defaults to empty on purpose, because Fledge reads the `fledge.yaml` beside your app.
Configuration has one home rather than two:

```yaml
- uses: TheOutdoorProgrammer/quill@v1
  with:
    publish: fledge
    fledge-token: ${{ secrets.FLEDGE_TOKEN }}
```

Drop `fledge-token` entirely and add `id-token: write` to the job to authenticate with a workload identity token instead, so there is no stored secret at all.

One thing worth knowing: quill checks the archive exists **before** it cuts a tag, but only when you pass `fledge-ipa`.
When the path comes from `fledge.yaml`, quill never sees it, and a missing archive fails after the tag is cut instead of before.
Pass `fledge-ipa` as well if you want that guard to run before Quill reserves a version.

## How the version is worked out

| Latest tag | scope | bump | Next |
| --- | --- | --- | --- |
| none | Release | `patch` | `v0.0.1` |
| none | Release | `minor` | `v0.1.0` |
| none | Release | `major` | `v1.0.0` |
| `v1.2.0` | Release | `patch` | `v1.2.1` |
| `v1.2.0` | Release | `minor` | `v1.3.0` |
| `v1.2.0` | Release | `major` | `v2.0.0` |
| `v1.2.0` | Release Candidate | `minor` | `v1.3.0-rc.1` |
| `v1.3.0-rc.1` | Release Candidate | any | `v1.3.0-rc.2` |
| `v1.3.0-rc.1` | Release | any | `v1.3.0` |

Two rules are worth stating outright, because they are the ones that surprise people:

**Promoting a candidate ignores the bump.**
`v1.3.0-rc.1` *is* `v1.3.0` in rehearsal.
Bumping again would ship a release the candidate never tested and strand `v1.3.0` at a version that never happens.

**A candidate continues the line it is on.**
Once `v1.3.0-rc.1` exists the next candidate is `rc.2` for the same version, not a candidate for a further one.

With no tags at all the bump applies to an implicit `v0.0.0`, so a project that means to open at `1.0.0` says `major` and gets it.

Tags quill does not recognise are dropped rather than guessed at, because one misread tag picks the wrong version for every release after it.
That includes foreign prerelease shapes like `v1.3.0-beta.1` and the moving major aliases quill creates itself.

## Pinning

Quill moves a `vN` tag to each release, the way `actions/checkout@v4` does, so `@v1` keeps working and keeps getting fixes:

```yaml
- uses: TheOutdoorProgrammer/quill@v1        # tracks every v1.x.y
- uses: TheOutdoorProgrammer/quill@v1.4.2    # frozen
```

The alias never moves for a release candidate, and it moves last, only once everything published.
A failed release leaves it pointing where it was.

Set `major-alias: "false"` if you would rather it did not.

## What it refuses to do

| It refuses | Because |
| --- | --- |
| Release off a non-default branch | The tag points at history that is not on main, which cannot be unpicked afterwards |
| Release from a shallow checkout | There are no tags to count from, so the version would silently restart |
| Publish an archive that does not exist, or two that match | A publisher would fail after the tag was cut, or pick one at random |
| An unknown `bump`, `scope` or `publish` value | A typo that fell back to a default would ship the wrong version with no warning |

## Recovering a failed release

If the release fails after Quill pushes the version tag and before any publication step starts, Quill attempts to delete the tag locally and remotely.
The next plan can reuse the version once cleanup succeeds.
Check the run log and the remote tag if cleanup reports a warning.

Once GoReleaser, Fledge, Docker's image push, or GitHub Release creation starts, Quill keeps the tag even if that step or a later one fails.
The next plan uses the retained tag when calculating a new version.
Use the run log to identify the attempted publishers and the version tag to identify the original commit.
Check the GitHub Release and its assets, Fledge, and any registry tags and image digests that the run could have written, including moving image tags such as `latest` and `production`.
Keep the version tag in place while you complete any missing publication from its exact commit or withdraw the partial artifacts and cut a new release.

## Inputs

| Input | Default | |
| --- | --- | --- |
| `bump` | `patch` | `patch`, `minor` or `major` |
| `scope` | `Release` | `Release` or `Release Candidate` |
| `publish` | `none` | Any of `goreleaser`, `fledge` and `docker`, comma or newline separated, or `none`. Order is fixed |
| `dry-run` | `false` | Do everything side-effect free and stop before tagging |
| `release-branch` | `refs/heads/main` | The only ref a release may come from. Empty allows any |
| `source-sha` | | Full lowercase checkout commit required before publishing. Docker revision and `COMMIT` use this verified source |
| `major-alias` | `true` | Move the `vN` tag. Never moves for a candidate |
| `working-directory` | `.` | The checkout to release from |
| `env` | | `KEY=value` lines exported before publishing |
| `github-token` | `github.token` | Used to tag and to create the release |
| `github-release` | `auto` | `auto` leaves it to GoReleaser when GoReleaser is publishing |
| `goreleaser-version` | `~> v2` | |
| `goreleaser-args` | `release --clean` | The dry run is always a snapshot |
| `docker-images` | `ghcr.io/<repo>` | Lowercased, because a registry path cannot carry the owner's capitalisation |
| `docker-registry` | `ghcr.io` | Logged in to, and used to build the default image name |
| `docker-login` | `true` | Turn off if the job already logged in |
| `docker-username` | `github.actor` | |
| `docker-password` | `github.token` | Enough for `ghcr.io` |
| `docker-context` | `.` | |
| `docker-file` | | Empty means the default for the context |
| `docker-platforms` | `linux/amd64,linux/arm64` | |
| `docker-build-args` | | Extra args. `VERSION` and `COMMIT` are passed first; an explicit `source-sha` takes precedence over a custom `COMMIT` |
| `docker-tags` | | `metadata-action` spec. Empty means semver plus a guarded `latest` and `production` |
| `docker-cache` | `true` | Use the Actions build cache |
| `docker-dry-run` | `true` | Build without pushing before tagging |
| `fledge-server` | | Empty defers to `fledge.yaml` |
| `fledge-token` | | Empty uses a workload identity token |
| `fledge-audience` | | Empty defaults to the server URL |
| `fledge-ipa` | | Also enables the pre-tag archive check |
| `fledge-notes` | | Empty defers to `fledge.yaml`, then the commit subject |
| `fledge-fail-on-development-signing` | | Empty defers to `fledge.yaml` |
| `fledge-secure` | `false` | Keep the server URL out of the log and summary |
| `tap-app-id` | | With `tap-private-key`, mints `HOMEBREW_TAP_GITHUB_TOKEN` |
| `tap-private-key` | | |
| `tap-repository` | `homebrew-tap` | What the minted token may reach |

## Outputs

| Output | |
| --- | --- |
| `version` | The version cut, for example `v1.2.0` |
| `previous` | The tag this follows, empty for a first release |
| `range` | The commit range between the two |
| `prerelease` | Whether this is a candidate |
| `released` | Whether a tag was actually cut. `false` for a dry run |
| `publish-order` | Publishers selected by the plan, in planned execution order |
| `image-tags` | The image tags that were pushed |
| `image-digest` | Digest of the pushed image |
| `page-url` | Fledge install page to open on a device |
| `install-url` | Fledge `itms-services` manifest URL |

## How it is built

The primary release logic is a Go binary committed to `dist/` for `linux` and `darwin` on `amd64` and `arm64`.
The Apple signing helper has separate macOS-only binaries under `apple-signing/dist/`, so its Apple API dependencies do not inflate the platform-neutral release action.
Nothing is downloaded and no toolchain is installed, so the action runs identically on a Linux release runner and a macOS iOS runner.

A committed binary that no longer matches the source beside it is a silent lie, so CI rebuilds both binary sets and diffs them on every change.
That only works if builds are reproducible, which is why `make dist` pins the Go toolchain exactly, strips VCS stamping, and passes `-trimpath`.

```console
make test          # go test -race
make lint          # gofmt, vet, golangci-lint
make dist          # rebuild the committed binaries
make verify-dist   # rebuild and fail if anything changed
```

Quill releases itself with itself.
Its own `release.yml` uses `uses: ./` rather than a pinned tag, so a change that breaks the release path fails in quill's own release before anyone else can pin it.

The decisions worth not re-litigating are in [`adr/`](adr/).
