<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
    <img alt="tokk" src="assets/logo.svg" height="56">
  </picture>
</p>

<p align="center">
  <strong>A fast, token-efficient browser for AI agents.</strong><br>
  It knocks before it buys.
</p>

<p align="center">
  <a href="#why-tokk">Why tokk</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#status">Status</a> ·
  <a href="#security">Security</a>
</p>

<p align="center">
  <img alt="A tokk session: read outlines the page in 312 tokens, then act clicks Add to cart and knocks before the irreversible Pay now, waiting for Touch ID." src="assets/terminal-animated.svg" width="100%">
</p>

<p align="center"><sub>Design preview with illustrative output. There is no release yet.</sub></p>

## Why tokk

- **Two tools, not twenty.** `act` does things, `read` reads only what matters.
- **Several steps per call.** An agent does not pay one round trip per click.
- **Small context.** Outlines, in-page search and diffs instead of full pages.
- **It knocks first.** Irreversible steps (pay, confirm, delete) wait for your Touch ID or macOS password.
- **Local and deterministic.** No LLM inside the tool, so it works with any model.

## How it works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/how-it-works-dark.svg">
    <img alt="Pipeline: agent, tokk client, Unix socket, daemon, approval gate (Touch ID), Chromium." src="assets/how-it-works.svg" width="100%">
  </picture>
</p>

A thin Go client talks over a Unix socket to a long-lived Go daemon, started by launchd, that drives Chromium over CDP (go-rod). Output is one JSON document on stdout, with a stable, versioned schema.

## Benchmarks

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/bench/tokens-dark.svg">
    <img alt="Median page size relative to the tokk outline: CDP AX tree 64x more, raw HTML 14x more, Playwright MCP 5.1x more, agent-browser 3.1x more, agent-browser -i 1.1x less, innerText 1.9x less." src="assets/bench/tokens.svg" width="100%">
  </picture>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/bench/latency-dark.svg">
    <img alt="Read latency per site: warm p50 from 509 ms to 5.2 s, with p95 and cold read." src="assets/bench/latency.svg" width="100%">
  </picture>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/bench/parallel-dark.svg">
    <img alt="Reading 8 sites at once was 1.5 to 1.8 times faster than one by one; two of three rounds hit network stalls." src="assets/bench/parallel.svg" width="100%">
  </picture>
</p>

On eight public sites the tokk outline was a median 5.1× smaller than a Playwright MCP snapshot, but we do not win everywhere: agent-browser's `snapshot -i` is about the same size, and plain `innerText` is smaller, though it has no structure to act on. This is one run on one Mac over the public internet with network stalls, so treat the latency tails and the parallel speedup as indicative ([method and raw numbers](test/perf/RESULTS.md)).

## Status

Design phase. There is no code and no release yet.

Read the [design](docs/design.md), the [architecture](docs/architecture.md) and the [threat model](THREAT_MODEL.md).

| Platform | Plan |
| --- | --- |
| macOS | First |
| Linux, Windows | Later |

## Security

The agent must run isolated (a separate user or a container) with access only to the daemon socket. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## License

Apache-2.0. See [LICENSE](LICENSE).
