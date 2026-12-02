# Contributing to Leash

Thanks for helping. Bug reports, ideas, docs fixes and code are all welcome.

## Ways to help

- **Report a bug or suggest an idea** with the
  [issue templates](https://github.com/simplyzee/leash/issues/new/choose).
- **Pick up an issue.** Ones labelled
  [`good first issue`](https://github.com/simplyzee/leash/labels/good%20first%20issue)
  are small and self-contained. Comment on it first so nobody else starts the same thing.
- **Try Leash on your platform** and say what happened, especially on
  [EKS, GKE or AKS](docs/managed-kubernetes.md), which aren't tested end to end yet.
- **Fix the docs.** Every page on [leash.simplyzee.dev](https://leash.simplyzee.dev/docs/)
  has an "Edit page" link.

For something bigger than a bug fix, open an issue to talk it through before
writing the code.

Found a security problem? Don't open an issue: follow [SECURITY.md](SECURITY.md).

## Set up

You need Go (the version in `go.mod`), Docker, kubectl and
[kind](https://kind.sigs.k8s.io) for the demo cluster.

```sh
git clone https://github.com/simplyzee/leash && cd leash
make test           # unit tests, after generating code and running go vet
make test-envtest   # controllers against a real API server
make demo-up        # kind with Cilium, Vault, Leash and a sample agent
make demo           # walks through every guardrail
make demo-down
```

`make help` lists everything else.

## Making a change

- **API changes** (`api/v1alpha1`): run `make manifests chart-sync` to
  regenerate the CRDs and RBAC and copy them into the chart. Commit the
  generated files.
- **Tests:** add or update tests for what you change. Controller behaviour
  belongs in the envtest suites; parsing and pure logic in unit tests.
- **Docs:** if users will notice the change, update the page in `docs/`. Docs
  link to each other as relative `.md` files.
- **The website:** `cd site && npm ci && npm run dev` serves it, docs included,
  on http://localhost:4321.

## Pull requests

- Keep each pull request to one change, with a description of what it does and why.
- CI runs unit, envtest and Vault tests, lints the chart and Krew manifest, and
  runs the demo end to end with Helm and with plain manifests. It needs to pass
  before merging.
- Write commit messages that say what changed and why.

By contributing, you agree that your contribution is licensed under the
[Apache License 2.0](LICENSE), the same as the project.
