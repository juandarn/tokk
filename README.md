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
