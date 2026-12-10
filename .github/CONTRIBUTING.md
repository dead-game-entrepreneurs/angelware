# Contributing

Submit changes through a pull request targeting `main`. The GitHub Actions `go`
and `audit-and-image` checks must pass against the latest base branch before
merging. Run the same checks locally with the commands in the
[README](../README.md#development); format Go code with `scripts/go fmt ./...`.
Changes need the repository owner's review (`CODEOWNERS`), and CodeRabbit
reviews every pull request. Resolve review conversations before merging.

External contributors' workflow runs need maintainer approval before they start.
A workflow approval allows CI to run; it does not approve or merge the code.

A merge to `main` deploys to production once CI passes
([automatic deployment](../docs/deployment.md#automatic-deployment)) and
restarts the server when the image changed, so merge when a restart is
acceptable. Changes to a game's wire behavior or connectivity need the client
evidence described in [AGENTS.md](../AGENTS.md#work-from-client-evidence).

Keep runtime configuration, credentials, game binaries, captures, and player data
out of commits. Use the private reporting process in [SECURITY.md](SECURITY.md) for
vulnerabilities. Dependabot changes require review and are not merged automatically.
