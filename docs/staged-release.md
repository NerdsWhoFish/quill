# Staged releases

A composite action cannot choose a runner for one of its steps.
If a release needs macOS to build an iOS archive and Linux to build a container image, keep only the platform-specific build on macOS and hand its output to Quill.

The staged path has two pieces:

- `TheOutdoorProgrammer/quill/stage@v1` uploads caller-built files as a short-lived workflow artifact.
- `TheOutdoorProgrammer/quill/.github/workflows/staged-release.yml@v1` downloads those files on Ubuntu and runs the normal Quill action there.

The reusable workflow still runs GoReleaser, Fledge, and Docker in Quill's fixed order.
GoReleaser and Docker therefore share a filesystem, so a Dockerfile can consume files GoReleaser wrote to `dist/` without another upload/download cycle.

## Example

```yaml
jobs:
  ios:
    runs-on: macos-latest
    steps:
      - uses: actions/checkout@v5

      # The repository still owns its certificate, provisioning, archive, and
      # export commands. Quill does not try to describe an arbitrary iOS build.
      - run: ./scripts/build-ios.sh

      - id: stage
        uses: TheOutdoorProgrammer/quill/stage@v1
        with:
          path: ${{ runner.temp }}/export/MyApp.ipa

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
      publish: goreleaser,fledge,docker
    secrets:
      fledge-server: ${{ secrets.FLEDGE_URL }}
    permissions:
      contents: write
      packages: write
      id-token: write
```

`fledge-ipa` is relative to the root of the staged artifact.
The example stages one file, so the downloaded path is simply `MyApp.ipa`.

The caller owns permissions.
Grant `contents: write` for tags and GitHub releases, `packages: write` when Docker pushes to GHCR, and `id-token: write` when Fledge or cosign uses workload identity.
Add the attestation permissions when the corresponding Quill inputs are enabled.

## Publisher runner

The reusable workflow accepts a `runner` label and defaults to `ubuntu-latest`.
For a private Linux runner, set `runner` under the called job's `with` block.
The runner needs the tools for the selected publishers. Image builds require
Docker and Buildx.

## GCP Artifact Registry

The reusable workflow can mint a short-lived Artifact Registry credential through GitHub OIDC.
Pass both identity inputs and grant `id-token: write` to the called job:

```yaml
  release:
    needs: ios
    uses: TheOutdoorProgrammer/quill/.github/workflows/staged-release.yml@v1
    with:
      artifact-name: ${{ needs.ios.outputs.artifact-name }}
      fledge-ipa: MyApp.ipa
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

`gcp-workload-identity-provider` and `gcp-service-account` are optional, but setting only one is an error.
When both are empty, registry authentication works exactly as before: explicit `docker-username` and `docker-password` values take priority, followed by the job actor and token used for GHCR.
When both GCP inputs are present and no explicit registry credential is supplied, Quill uses the minted access token with Artifact Registry's `oauth2accesstoken` username.
The authentication action does not create a credentials file because GoReleaser rejects a dirty checkout.

A dry run still crosses the runner boundary and downloads the artifact.
Quill then performs its normal pre-tag builds and checks without cutting a tag or publishing anything.

## Recovering a failed staged release

The staged workflow runs the composite action at the workflow's own commit.
A failure while building, staging, or downloading the workflow artifact occurs before Quill tags the release.
Once the composite action runs, it applies the [same version tag and artifact recovery rules as a direct release](../README.md#recovering-a-failed-release).
Use the publish job log to identify which destinations to inspect.
If you complete the existing release, use the staged files from that run or reproduce them from the commit named by the retained version tag.
To cut a new release after reconciling the partial artifacts, stage the files for the intended source commit and call the staged workflow again.
