# TG demo slice evidence

Verified 2026-12-29 using compiled TG binaries, an isolated PostgreSQL 17.12
database and a private scratch GitHub PR.

- The one-shot TG canary used the existing development credential provider with
  the operator's GitHub CLI login. GitHub confirmed `github.pull.get@1.0.0`
  and `github.pull.comment@1.0.0`. Both returned `post_tool`. The provider
  result ID for the write was `8178718951`.
- Codex App Server `0.180.0` discovered both tool versions and invoked them
  over the compiled stdio bridge. A temporary AG integration fixture used
  the real Seam B HTTP handler, mTLS verifier, Run and lease state, PostgreSQL
  evidence store and a test policy evaluator. The policy allowed the read of
  the exact owner-qualified scratch PR and denied the second write probe. Codex received
  `post_tool` for the live read and `authorization_denied` for the comment
  probe. AG received two operation requests. The Codex process received only
  the socket path as its bridge configuration, and the fixture removed the
  GitHub credential from the Codex environment. GitHub still showed one canary
  comment after the probe.
- Homelab inspection found AR and LLMGW workloads. This evidence covers local
  TG and the temporary AG fixture. Homelab deployment and the integrated AR
  Run remain outside this check.

The build, lint, unit, race, PostgreSQL integration, migrations, MCP
conformance and license checks passed. The aggregate `make verify` gate
stopped at `govulncheck`. The demo and its unchanged parent reported the same
22 reachable vulnerability IDs in the pinned Go toolchain and dependencies.

Reproduce the live path with the [scratch PR runbook](operations/github-mcp-demo.md).
