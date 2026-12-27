# Changelog

Follows [Keep a Changelog](https://keepachangelog.com) and [Semantic Versioning](https://semver.org).

## Unreleased

## 1.0.0-rc.1 - 2026-12-27

A candidate for v1. Six of 25 targets have no passing result yet: [latency and the 24-hour soak](https://github.com/Siddhesh-source/seki/issues/128), [outages and overload](https://github.com/Siddhesh-source/seki/issues/51). No independent person has reviewed its security.

### Added
- An image, a Helm chart, Compose with dashboards and alarms, runbooks, and `seki-probe`, which checks from outside that a limit holds.
- `seki restored` and `seki release`: strict limits stay closed after a restore from a backup.
- Signed releases with a list of contents and provenance, and `deploy/verify.sh` to check one.
- Metrics for the revision of the policies and the memory of Redis.
- Limits across regions, limits that follow signals of the service behind them, and weighted shares with reserves.
- Budgets for hot keys (the `leased` profile), a memory of refusals, and limits on work in progress over REST and gRPC.
- A control plane: versions of policies, shadow, canary, rollback, simulation, roles, an audit log, and `sekictl`.
- `policy_version` in every decision, and `max_age` for policies.
- Specification, design, guarantees, threat model and ten tickets for v1.
- Checks for commit messages, documents, requirements and benchmark results.
- Policies with precedence, exemptions and canonical addresses, and decisions over several limits at once.
- A strict backend on PostgreSQL with a synchronous standby, and Redis with Sentinel or as a cluster.
- Request IDs, and a safe way to give quota back.
- Six algorithms as Redis scripts, each compared with a plain model.
- Tools for proof: a bound checker, a load rig, breakable Redis and PostgreSQL servers for tests, and guards that check the tests.
- A node that starts, reports its health and stops cleanly. It makes no decisions yet.
