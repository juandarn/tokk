<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/banner-dark.svg">
    <img alt="tokk — a fast, token-efficient browser for AI agents. It knocks before it buys." src="assets/banner-light.svg" width="100%">
  </picture>
</p>

# tokk

A fast, token-efficient browser for AI agents — it knocks before it buys.

## Status

Design phase. There is no code and no release yet.

## What it looks like (design preview)

An illustration of the intended session. This is a design preview, not captured output: no release exists yet.

<p align="center">
  <img alt="Design preview of a tokk terminal session: a read, then an act that waits for Touch ID approval before an irreversible click." src="assets/terminal-animated.svg" width="100%">
</p>

## What it is

- Two tools for agents: `act` to do things, `read` to read only what matters.
- Several steps per call, so an agent does not pay one round trip per click.
- Diffs and in-page search instead of full pages, to keep token usage low.
- Irreversible steps (pay, confirm, delete) require the human's approval with Touch ID or the macOS password.
- Runs locally. Deterministic and provider-agnostic: there is no LLM inside the tool.

## Planned architecture

Thin Go client `tokk` -> Unix socket -> long-lived Go daemon driving Chromium over CDP (go-rod), started by launchd.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/how-it-works-dark.svg">
    <img alt="Pipeline: agent, tokk client, Unix socket, daemon, approval gate (Touch ID), Chromium." src="assets/how-it-works.svg" width="100%">
  </picture>
</p>

Output is JSON on stdout, with a stable, versioned schema.

## Platforms

macOS first. Linux and Windows later.

## Security

See [SECURITY.md](SECURITY.md). The agent must run isolated (a separate user or a container) with access only to the daemon socket.

## License

Apache-2.0. See [LICENSE](LICENSE).
