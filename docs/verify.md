---
title: Verify a release
description: Check that Leash images, charts and binaries were built by the project's release workflow, and read their SBOM.
---

Leash sits in the path of your agents' traffic, so it's worth checking you run
what the project built. From v0.5.0, every release is:

- **signed with cosign:** the image and the OCI chart, keyless, through GitHub
  Actions' OIDC identity. There are no keys to manage or leak.
- **attested:** GitHub build provenance for the image, the chart, the
  `kubectl-leash` archives and `install.yaml`, showing which workflow run, commit
  and tag produced them.
- **listed:** an SPDX SBOM of the image, attached to the GitHub release as
  `leash_<tag>_image.spdx.json`.

Releases before v0.5.0 have none of these.

## The image

With [cosign](https://docs.sigstore.dev/cosign/system_config/installation/):

```sh
cosign verify ghcr.io/simplyzee/leash:0.5.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github.com/simplyzee/leash/\.github/workflows/release\.yml@refs/(tags/v.*|heads/main)$'
```

Or with the GitHub CLI, which also checks the provenance:

```sh
gh attestation verify oci://ghcr.io/simplyzee/leash:0.5.0 --repo simplyzee/leash
```

Images built from `main` (`:main`, `:sha-<short>`) are signed too, but have no
provenance attestation.

## The chart

```sh
cosign verify ghcr.io/simplyzee/charts/leash:0.5.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github.com/simplyzee/leash/\.github/workflows/release\.yml@refs/(tags/v.*|heads/main)$'

gh attestation verify oci://ghcr.io/simplyzee/charts/leash:0.5.0 --repo simplyzee/leash
```

The chart on charts.simplyzee.dev is the same file as the one attached to the
GitHub release, so you can check a downloaded copy:

```sh
helm pull simplyzee/leash --version 0.5.0
gh attestation verify leash-0.5.0.tgz --repo simplyzee/leash
```

## kubectl-leash and install.yaml

```sh
gh release download v0.5.0 --repo simplyzee/leash --pattern 'kubectl-leash_v0.5.0_linux_amd64.tar.gz' --pattern install.yaml
gh attestation verify kubectl-leash_v0.5.0_linux_amd64.tar.gz --repo simplyzee/leash
gh attestation verify install.yaml --repo simplyzee/leash
```

## Enforce it in the cluster

To refuse unsigned Leash images, give your admission policy engine the same
issuer and identity. For example, with the
[Sigstore policy controller](https://docs.sigstore.dev/policy-controller/overview/):

```yaml
apiVersion: policy.sigstore.dev/v1beta1
kind: ClusterImagePolicy
metadata:
  name: leash
spec:
  images:
  - glob: ghcr.io/simplyzee/leash**
  authorities:
  - keyless:
      url: https://fulcio.sigstore.dev
      identities:
      - issuer: https://token.actions.githubusercontent.com
        subjectRegExp: ^https://github.com/simplyzee/leash/\.github/workflows/release\.yml@refs/(tags/v.*|heads/main)$
```

## The SBOM

```sh
gh release download v0.5.0 --repo simplyzee/leash --pattern 'leash_v0.5.0_image.spdx.json'
```

It lists every Go module and OS package in the image, in SPDX JSON, for your
scanner of choice (for example `grype sbom:leash_v0.5.0_image.spdx.json`).
