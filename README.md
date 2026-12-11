# tokk

A fast, token-efficient browser for AI agents — it knocks before it buys.

## Status

Design phase. There is no code and no release yet.

## What it is

- Two tools for agents: `act` to do things, `read` to read only what matters.
- Several steps per call, so an agent does not pay one round trip per click.
- Diffs and in-page search instead of full pages, to keep token usage low.
- Irreversible steps (pay, confirm, delete) require the human's approval with Touch ID or the macOS password.
- Runs locally. Deterministic and provider-agnostic: there is no LLM inside the tool.

## Planned architecture

Thin Go client `tokk` -> Unix socket -> long-lived daemon (Node + Playwright, started by launchd) -> Chromium.

Output is JSON on stdout, with a stable, versioned schema.

## Platforms

macOS first. Linux and Windows later.

## Security

See [SECURITY.md](SECURITY.md). The agent must run isolated (a separate user or a container) with access only to the daemon socket.

## License

Apache-2.0. See [LICENSE](LICENSE).
