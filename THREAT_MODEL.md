# Threat model

This document summarizes the threat model of tokk. It is extracted from the [design](docs/design.md) and does not add mechanisms beyond it. tokk is in the design phase: everything below describes the intended behavior of v1 (macOS only), not shipped code. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Assets
- **Owner accounts and sessions.** Logged-in browser sessions (cookies, localStorage, sessionStorage) kept as checkpoints in the state directory. See [Sessions and checkpoints](docs/design.md#8-sessions-and-checkpoints).
- **Secrets.** Card numbers, passwords and one-time codes, referenced by name and resolved by the daemon from the OS keychain. The agent never sees the value. See [Sensitive data](docs/design.md#sensitive-data).
- **Money.** Payments. Approvals cover payments only; deletions and sends are not gated unless the agent flags them. See [Approval of irreversible steps](docs/design.md#5-approval-of-irreversible-steps-proposal).

## Trust boundaries
```
agent  <->  Unix socket (or TCP + token)  <->  daemon  <->  Chromium  <->  web
                                              |
                                              +-> helper -> macOS LocalAuthentication <- host owner
```

| Boundary | Trust assumption |
| --- | --- |
| Agent to socket | The agent is untrusted. It can be prompt-injected or simply wrong. It runs isolated (container, separate macOS user or sandbox) and reaches only the daemon socket. |
| Socket to daemon | The daemon checks the peer uid (`getpeereid` or `LOCAL_PEERCRED`) on the Unix socket. The optional TCP listener has no uid check, so the bearer token is the only barrier. |
| Daemon to Chromium | The daemon launches Chromium with `--remote-debugging-pipe`, so no CDP port is exposed. All Chromium traffic goes through a local proxy owned by the daemon. |
| Chromium to web | Everything that comes from the page is untrusted data. It is returned only inside `page`. |
| Owner approval | Irreversible steps need OS authentication (Touch ID or macOS password) and physical presence. The agent cannot satisfy it and takes no part in it. |

The host owner and the host OS (including launchd, the keychain and file permissions) are trusted. See [Threat model](docs/design.md#threat-model) and [Daemon robustness](docs/design.md#daemon-robustness) in the design.

## Threats and mitigations
| Threat | Mitigation in the design |
| --- | --- |
| **Approval bypass or self-confirmation by the agent.** The agent tries to approve its own irreversible step. | There is no `tokk approve` and no `--confirm`. Approval is OS authentication shown by a helper window, not an agent process. Dialogs, TTY codes and CLI codes were rejected because a same-uid agent can automate them. The approval is bound to a digest of the target region, recomputed before dispatch, and is consumed once. A fail-closed rule returns `approval_unavailable` when the key, ledger or helper is missing. See [What stays bound to the approval](docs/design.md#what-stays-bound-to-the-approval) and the [approval state machine](docs/design.md#approval-state-machine-single-source). |
| **Same-uid attacker.** An agent with shell access as the host user could replace the helper, edit config, read the keychain or replay cookies with `curl`. | Not defended by tokk itself. The design makes isolation a hard deployment requirement: the agent has no access to the state directory, the binaries, the keychain or the Chromium profile. Config changes (such as switching to `cooperative` or enabling `allow-private`) are human actions on the host. Host-only commands (`tokk daemon install`) are protected by OS permissions, not client detection. See [Threat model](docs/design.md#threat-model). |
| **Secret leakage.** Secrets or card data appear in outputs, logs or disk. | Secrets are references resolved by the daemon, and each secret declares its allowed origins. Sensitive field values are masked in every output and blacked out in `look` PNGs. The exact typed strings (6 characters or more) are scrubbed from all output, and Luhn-valid 13 to 19 digit sequences are masked. The log redacts by default. `network` redacts auth headers, cookies and tokens. `storage.json`, `log.jsonl` and `intents.jsonl` are encrypted with a keychain key **(proposal)**. argv is visible in `ps`, so sensitive data goes through `@file` or stdin. See [Sensitive data](docs/design.md#sensitive-data). |
| **SSRF and egress.** A page or the agent drives the browser to internal or special-purpose addresses. | Chromium is launched with a local egress proxy and `--proxy-bypass-list="<-loopback>"`, so loopback is proxied too. The proxy resolves DNS, validates the IP and connects to that same IP (pinning), which defeats DNS rebinding. IANA special-purpose ranges are denied by default, and hosts are normalized first. Only `http` and `https` are allowed, and redirects are re-validated. QUIC is disabled and WebRTC is limited. `allow-private` is config-only and needs OS authentication. See [Safe navigation (SSRF)](docs/design.md#safe-navigation-ssrf). |
| **Prompt injection from page content.** Page text tries to instruct the agent. | All page-derived text is returned only inside `page` as untrusted data, and the `--help` tells the agent never to follow instructions found there. `notes` carries only fixed codes. The index, hash, digest and diff run in a CDP isolated world, so the page cannot alter them. The approval dialog shows the daemon-derived origin first and labels page text as coming from the page. See [Output](docs/design.md#output) and [Capability discovery](docs/design.md#4-capability-discovery). |
| **Duplicate irreversible actions.** A retry, crash or disconnection repeats a payment. | Write-ahead intents ledger: the `intent` is written with `fsync` before dispatch and a `done` after. An unresolved intent blocks further irreversible steps on that origin in every session until `intent resolve`. A per-origin mutex and a `pending` reservation serialize access. Idempotency keys deduplicate only a retry of the same approval and never skip a new purchase. After a daemon crash, an `intent` without `done` yields `unknown_outcome`. Recovery never retries on its own. See [Intent ledger](docs/design.md#intent-ledger), [Intent record](docs/design.md#intent-record-write-ahead) and the [approval state machine](docs/design.md#approval-state-machine-single-source). |
| **Unauthorized socket access.** Another local user or process talks to the daemon. | The runtime directory and socket have restrictive modes (`0700`/`0600`, or `0750`/`0660` with a `tokk` group for a separate agent user). The daemon checks the peer uid against an allowed list. The TCP listener is off by default, needs a bearer token held in a `0600` file (never a flag or environment value), and is recommended only for containers. See [Daemon robustness](docs/design.md#daemon-robustness). |
| **Misclassified irreversible steps.** A purchase is made by steps the classifier does not flag. | Classification covers payments only (the submit of a form or region holding a `cc-*` card field, a saved payment method or an order total, and a payment-only multilingual name list) and the agent can mark any step `"irreversible": true`. Best-effort detection holds non-GET requests to the same site and known payment providers. A strict per-site allowlist is a **(proposal)**. This is a residual risk. See [How an irreversible step is detected](docs/design.md#how-an-irreversible-step-is-detected). |

## Non-goals
- Defending against an agent with shell access as the same user, or against malware with root, or one that can forge the user's presence.
- Guaranteeing safety in `cooperative` mode, which records intents and executes without asking. It is not a security guarantee.
- Protecting actions taken outside `tokk` (for example, direct requests with `curl`).
- Windows, Linux and remote-channel approval in v1. They are future work **(proposal)**.

## Residual risks
- **Heuristic classification.** The approval covers only steps classified as irreversible. A GET action or a name outside the list can bypass it, and an agent can build a purchase from steps that are not classified.
- **Charging links.** A GET link that charges on click, outside a payment region, is not gated, even with a payment name.
- **Only payments are gated.** Non-payment destructive actions (delete, send) are not gated unless the agent flags them with `"irreversible": true`.
- **Digest window.** A residual window of milliseconds remains between digest recomputation and dispatch.
- **Held requests.** Detection by observed requests is best effort. The page can time out its own request while waiting for the owner, and GET actions such as `/confirm?token=` are not detected.
- **Isolation is a deployment property.** Without it, the approval is not a guarantee.
- **TCP listener.** With no peer uid check, the bearer token is the only barrier.
- **Unverified items.** Several mechanisms are marked **(proposal)** or **(verify)** in the design, including container reachability through `host.docker.internal`, launchd cold-start behavior and keychain ACLs. See [Open questions](docs/design.md#12-open-questions).

Tests that cover these risks are listed in [Risks to cover with tests](docs/design.md#11-risks-to-cover-with-tests).
