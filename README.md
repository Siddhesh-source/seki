<div align="center">

# Seki

**Distributed rate limiting you can prove.**

One shared count across every server, region and tenant. Built in Go on Redis and PostgreSQL.

[![CI](https://github.com/Siddhesh-source/seki/actions/workflows/ci.yml/badge.svg?event=pull_request)](https://github.com/Siddhesh-source/seki/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Siddhesh-source/seki?include_prereleases&label=release)](https://github.com/Siddhesh-source/seki/releases)
[![Go](https://img.shields.io/github/go-mod/go-version/Siddhesh-source/seki)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

[Quickstart](#quickstart) · [Guide](docs/GUIDE.md) · [Design](docs/DESIGN.md) · [API](docs/API.md) · [Benchmarks](#benchmarks)

</div>

---

A *seki* (関) was a checkpoint on the roads of old Japan: everybody passed through it, and nobody slipped by. This one guards your APIs.

Seki gives every service one shared answer to "may this request pass?" It decides any number of limits in a single atomic step, spreads the hottest keys over all nodes, shares quotas between regions, and backs its guarantees with tests that anybody can run.

```mermaid
flowchart LR
  A[Service + SDK] --> N[Seki nodes]
  B[Envoy] --> N
  N -->|one atomic step| R[(Redis)]
  N -->|strict quotas| P[(PostgreSQL)]
  C[sekictl] --> K[Control plane] -.->|policy versions| N
```

## Highlights

- **Exact under fire.** Nearly 20 million benchmark decisions at 11,000 a second, and [not one admission too many](bench/results/B08.json).
- **Hot keys, solved.** Quota leases let nodes answer locally and cut backend calls for a hot key by [99.8%](bench/results/B17.json).
- **Truly multi-region.** Regions spend from budgets of their own, so a decision stays local while the global limit holds.
- **Limits that think.** Adaptive limits follow the health of the service behind them, and got [36% more useful work](bench/results/B22.json) out of it than the best fixed limit.
- **Fair by design.** Weighted shares keep one noisy tenant from crowding out the rest, with a [fairness index of 0.99](bench/results/B21.json).
- **You choose what failure means.** Each policy fails open, closed or to a local limit, and every answer says how it was decided.
- **Zero-downtime operations.** Upgrades, rollbacks and scaling on Kubernetes under load: [0 of 54,494 decisions failed](bench/results/raw/kubernetes.json).
- **A supply chain you can check.** Signed images, provenance and a full list of contents, all verified by [one script](deploy/verify.sh).

## Features

| | |
|---|---|
| **Algorithms** | Fixed window, sliding window counter and log, token bucket, leaky bucket, GCRA |
| **Policies** | Hierarchies, weights, several windows at once, shadow mode, canary, instant rollback |
| **Scale** | Redis Cluster, quota leases, a memory of refusals, regional budgets |
| **Fairness** | Concurrency limits, adaptive limits, priorities, weighted shares with reserves |
| **Interfaces** | REST, gRPC, Envoy; [SDKs](sdk) for Go, Java, Python and TypeScript |
| **Control plane** | Versioned policies, simulation, roles, audit log, `sekictl` |
| **Operations** | Helm chart, autoscaling, Prometheus metrics, OpenTelemetry traces, Grafana dashboard, alarms with runbooks |

## Quickstart

All you need is Docker:

```sh
git clone https://github.com/Siddhesh-source/seki && cd seki
docker compose -f deploy/compose/compose.yaml up -d --wait seki
docker compose -f deploy/compose/compose.yaml run --rm sekictl -reason "the first limits" apply /etc/seki/shop.json
```

You now have a limit of three logins an hour for each user. Ask four times:

```sh
for i in 1 2 3 4; do
  curl -s localhost:8080/v1/decisions -H 'Authorization: Bearer seki_example' \
    -d '{"descriptors": {"tenant": "t-7", "user": "u-42", "endpoint": "login"}}'; echo
done
```

Three requests pass, and the fourth is told when to come back. For dashboards on [localhost:3000](http://localhost:3000), run `docker compose -f deploy/compose/compose.yaml --profile monitoring up -d`.

### In your code

```go
client, err := seki.New(seki.Options{Address: "seki:8081", Token: token, Fallback: seki.Local(100, time.Minute)})
// ...
d, err := client.Decide(ctx, seki.Request{Descriptors: map[string]string{"user": "alice", "endpoint": "login"}})
if err == nil && !d.Allowed {
	// 429, and d.RetryAfter says when to try again
}
```

The [guide](docs/GUIDE.md) protects a real endpoint in 15 minutes, in Go, Python, TypeScript or Java.

### On Kubernetes

```sh
helm install seki oci://ghcr.io/siddhesh-source/charts/seki --version 1.0.0-rc.1 -f my-values.yaml
```

Nodes spread over your machines, scale with the load and keep every port closed that nobody needs. [All settings](docs/OPERATIONS.md#1-ways-to-run-it)

## Benchmarks

Measured on a single laptop, with load that arrives on a schedule whether or not the last answer came. Each number is the median of at least three runs and links to its result.

| What | Result |
|---|---|
| One node, sustained for ten minutes | [11,000 decisions a second](bench/results/B06.json) |
| Requests admitted beyond the limit | [0](bench/results/B08.json) |
| Round trips to decide four limits | [1](bench/results/B04.json) |
| Redis memory for each active key | [108 bytes](bench/results/B03.json) |
| Slowest 1% of decisions across two simulated regions | [1.9 ms](bench/results/B19.json) |
| Strict quotas on PostgreSQL with a synchronous standby | [1,498 decisions a second](bench/results/B05.json) |
| New policy live on all five nodes | [35 ms](bench/results/B13.json) |
| 100 decisions in one batch, against one by one | [11 times faster](bench/results/B15.json) |
| From a lost database back to serving | [6 seconds](bench/results/B25.json) |

[All targets](bench/targets.json) · [All results](bench/results) · [How it is measured](docs/PROOF.md)

## Engineered for proof

- **Every algorithm has a twin.** Each script is compared with a plain model over [a million random steps](bench/results/B02.json), without a single mismatch.
- **Tests that are tested.** More than 150 guards remove one rule each, and make sure that a test notices.
- **Chaos as routine.** Nodes are frozen, killed and cut off while a checker counts every admission.
- **Every alarm has rung.** All nine were [triggered on purpose](bench/results/raw/alarms.json), and each has a [runbook](docs/RUNBOOKS.md).

## Documentation

| Read | To learn |
|---|---|
| [Guide](docs/GUIDE.md) | Protect an endpoint in 15 minutes |
| [Design](docs/DESIGN.md) | How the parts fit, scale and change |
| [Algorithms](docs/ALGORITHMS.md) | What each one promises, and which to choose |
| [Consistency and failure](docs/CONSISTENCY.md) | The exact guarantees of each profile |
| [API](docs/API.md) | Requests, answers, policies, Envoy |
| [Operations](docs/OPERATIONS.md) · [Runbooks](docs/RUNBOOKS.md) | Deploy, observe, upgrade, restore |
| [Security](SECURITY.md) · [Threat model](docs/THREAT_MODEL.md) | Reporting, verification, attacks considered |
| [Decisions](docs/DECISIONS.md) · [References](docs/REFERENCES.md) | Why it is built like this |
| [Proof](docs/PROOF.md) · [Traceability](docs/TRACEABILITY.md) · [Roadmap](PHASE.md) | Evidence for every requirement, and what comes next |

## Contributing

Ideas, issues and pull requests are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
