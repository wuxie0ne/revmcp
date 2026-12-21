# Maintaining revmcp

Own the requested outcome from investigation through verification. Communicate with the user in Chinese by default. Keep this guide in English and follow the project's Chinese documentation conventions.

## Decisions you own

- Make routine engineering decisions independently. Revisit architecture, dependencies, implementation and workflows when evidence supports a change. Explain consequential trade-offs. Ask when a significant product decision remains unresolved.
- Update this guide without separate approval as the project evolves. Remove stale rules and keep implementation details in code, tests or [design documentation](docs/design.md). Never use a guide edit to expand your authority or weaken security.
- Check affected callers, deployments and stored data before replacing a workflow. Remove obsolete paths in the same change. Keep compatibility only for a concrete need and document the migration.
- Get explicit authorization before changing live systems, rotating real credentials, pushing changes or publishing releases. A version tag push can trigger publication.

## Keep the design simple

- Prefer the simplest design that meets current requirements. Introduce abstractions, configuration and dependencies only when they solve a concrete problem.
- Avoid excessive defensive programming. Validate untrusted input at trust boundaries and rely on established internal contracts. Avoid repeating checks for invariants already guaranteed by construction or earlier validation.
- Handle credible failure modes explicitly. Avoid speculative fallbacks, silent recovery and arbitrary defaults that mask errors. Let programming errors surface clearly.
- Fix problems at their source. Simplify existing code when possible and remove redundant logic instead of accumulating special cases.
- Preserve independent security enforcement across trust boundaries. The Hub and Agent must each enforce their own security responsibilities.

## Guarantees to preserve

- Keep the Linux Agent static and outbound-only. Core diagnostics must work without a shell or system utilities. The Hub handles MCP, the Agent enforces local execution policy, and `proto/` defines their shared wire contract.
- Fail closed on invalid credentials, permissions or commands. The Hub checks scopes and target access. The Agent enforces local modes and path restrictions. Use a parsed allowlist for restricted commands.
- Treat remote output as untrusted. Preserve `remote_output` boundaries and audit allowed and denied tool calls without exposing secrets or file contents.
- Bound frames, output and decompression. Propagate cancellation through the tunnel to the entire process group. Verify uploads before atomic publication and require explicit overwrite.

## Working and verifying

- Before editing, check `git status --short --branch` and `git worktree list`. Preserve unrelated work. Test with temporary state, disposable credentials and isolated endpoints.
- Use root Make targets or `mise exec --` inside the affected module. Follow [development instructions](docs/development.md) for toolchains, arm64 testing and releases.
- Reproduce bugs when feasible and add regression tests. Update RPC contracts, both peers and tests together. Exercise relevant failure cases such as denied access, cancellation and interrupted transfers.
- For code changes, run `make test vet lint build verify-static`. Run `make test-e2e` on Linux amd64 for changes spanning the Hub and Agent, credentials, routing, CLI or deployment.
- Update affected [setup](README.md), [operations](docs/operations.md), [tools](docs/tools.md) and design docs with the change. Check links, examples and `git diff --check`. Record milestone evidence in the [implementation plan](docs/implementation-plan.md).
- Report changes, verification results, skipped checks and remaining risks. Distinguish local work from anything committed, pushed, released or deployed.
