# AGENTS.md

Guide for coding agents working on this repository.

## Status
Design phase. There is no code and no release yet. Do not invent features: implement what the design says.

## Where the design lives
- [docs/design.md](docs/design.md): the CLI design, including the approval state machine (rows T1 to T65), exit codes, config keys and the test list.
- [docs/architecture.md](docs/architecture.md): the base architecture.
- [THREAT_MODEL.md](THREAT_MODEL.md): assets, trust boundaries, threats and mitigations.

If code and design disagree, the approval state machine table in `docs/design.md` section 5 wins. Change the design in the same PR as the code that changes behavior.

## Decisions
- **Language:** Go. One module, one static binary `tokk`. The daemon is the subcommand `tokk daemon run`.
- **CDP:** go-rod. Chromium runs with `--remote-debugging-pipe`, never a CDP port.
- **Page script:** plain JavaScript, embedded in the binary with `go:embed` and injected in a CDP isolated world.
- **macOS helper:** a Swift program in `native/macos/` that calls LocalAuthentication.
- **Platform:** macOS only in v1. The daemon is a launchd LaunchAgent.

## Planned layout
From the repository-structure section of the design:

```
cmd/tokk/              single binary: client and `daemon` subcommand
internal/client/       args, schema validation, socket, JSON output, exit codes
internal/daemon/       server, session, approval, ledger
internal/cdp/          actionability, input, frames
internal/page/script/  embedded *.js
internal/extract/      structured data and BM25 candidates
native/macos/          Swift LocalAuthentication helper
schema/                JSON schema of steps, modes and output (single source)
test/fixtures/         local HTML pages
test/perf/             1k, 10k and 50k node pages
```

## Conventions
- Everything is in English: code, comments, docs, commit messages and PR text.
- Conventional commits (`feat:`, `fix:`, `docs:`, `test:`, `chore:`).
- No AI attribution trailers in commits or PR bodies (no `Co-Authored-By` for an AI, no "Generated with" lines).
- TDD: write the test first, watch it fail, then implement.
- The approval state machine is covered by a table-driven test with one case per row (T1 to T65). It asserts next state, `status` and exit code, OS dialog, reservation and intent.
- Tests run against local fixture pages. Never depend on real sites.
- Run only the tests you touch, plus `gofmt`. CI is the gate for the full suite.
- stdout carries exactly one JSON result. Diagnostics and event lines go to stderr.

## Never weaken the approval gate
- Do not add `tokk approve`, `--confirm`, an environment variable or any other way for the agent to approve an irreversible step.
- Do not make the client start the daemon or touch locks, pids or sockets.
- Do not accept security settings (mode, `allow-private`, retention windows, allowlists, the TCP listener, the token) by flag or environment variable. They are host config only.
- Keep fail-closed behavior: with no key, ledger or helper, return `approval_unavailable`.
- Write the `intent` (with `fsync`) before dispatch, and never start an irreversible step after a disconnection.
- Never return page-derived text outside `page`. `notes` holds only fixed codes.
- Any change to these rules needs a design change and a threat-model review first.
