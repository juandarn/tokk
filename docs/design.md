# CLI `tokk`: design of the first repository

General architecture: [architecture.md](architecture.md).

First repository of the project: a CLI that gives any agent with a terminal a browser with `act` and `read`. MCP and HTTP come later, on top of the same core. Items marked **(proposal)** have not been discussed yet.

In v1 there is **one local Chromium per user**, and local v1 is **macOS only**: the approval of irreversible steps uses the host owner's authentication (section 5). The distributed deployment from [architecture.md](architecture.md) (section 10) and other platforms come later.

Some state names in the approval state machine (section 5) were translated from the original Spanish design notes. The mapping is: `evaluando` is `evaluating`, `en_cola` is `queued`, `esperando` is `waiting`, `pendiente` is `open_detached`, `aprobada_sin_act` is `approved_detached`, `ejecutando` is `executing`, `hecho` is `completed`, `rechazada` is `rejected`, `vencida` is `expired`, `cancelada` is `cancelled`, `digest_cambiado` is `digest_changed`, `no_accionable` is `not_actionable`, `no_disponible` is `unavailable` and `olvidada` is `forgotten`.

**Deployment requirement**: the agent runs **isolated** (a container, or a separate macOS user, or a sandbox) and only accesses the daemon socket. Without that isolation, the approval is not a guarantee (section 5, "Threat model"). The daemon is installed and managed **by the human on the host machine** (`tokk daemon install|uninstall|status`, host-only commands: the guarantee is OS permissions, not client-side detection). **launchd** owns the daemon: the client never starts it or touches stale locks, pids or sockets (section 2).

## 1. Scope
**In v1**
- Platform: **macOS** (approval with LocalAuthentication).
- Commands `act`, `read`, `session`, `daemon` and `intent`.
- Stateful sessions, checkpoints and recovery.
- Reading: `outline`, `actions`, `search`, `extract`, `images`, `look`, `network`, `help`.
- `extract` without an LLM: structured data from the page and candidate fragments.
- Diff via MutationObserver.
- Confirmation of irreversible steps with OS authentication and physical presence, with an intent record written before execution and a ledger of unresolved intents.
- Cost of an operation on the page: one O(N) pass per document, then proportional to what changed (see real costs in section 7).

**Not in v1**
- MCP server and HTTP API (v2, same core).
- Distributed pool and Kubernetes deployment.
- Windows, Linux and remote-channel approval **(proposal)**, section 5.
- Recorded per-site recipes.
- Residential proxies.
- LLM inside the tool (an optional user-configured endpoint, and MCP sampling: future).

## 2. Architecture
A CLI is a process that starts and dies on every command. The page cannot live there. That is why there are two processes: a thin **CLI** and a **daemon** that keeps Chromium and the sessions.

```mermaid
flowchart LR
    AG["Agent with bash tool"] -->|"tokk act ..."| CLI["tokk CLI: parses, validates, prints JSON"]
    LD["launchd: LaunchAgent with socket activation and KeepAlive only on crash"] -->|"starts and restarts, the daemon checks in the socket"| D
    CLI <-->|"Unix socket, one JSON per line"| D
    HU["Host owner"] -->|"Touch ID or password"| OS["macOS LocalAuthentication"]
    D -->|"asks for owner authentication"| OS
    subgraph Daemon["Daemon (one process per user)"]
        D["tokkd daemon"] --> SM["Session manager"]
        SM --> CORE["Core: act / read"]
        CORE --> PW["go-rod / CDP"]
        CORE --> EX["Deterministic extract: structured data + BM25 candidates"]
        SM <--> CK[("state/sessions: checkpoints and log")]
        SM --> AP["Pending approvals"]
        SM --> IL[("state/intents.jsonl: intent ledger")]
    end
    PW --> CH["Chromium: 1 process, N contexts"]
    CH --> PG["Page + injected script"]
    PG --> WEB["Websites"]
```

| Component | Responsibility |
| --- | --- |
| **CLI** (`tokk`) | Parses arguments, validates the input against the schema, sends the request over the socket, prints the JSON and exits with an exit code. It **does not start the daemon** and does not touch locks, pids or sockets: if the daemon does not answer, it returns `daemon_error` (6, retryable). It resolves `@file` (steps, jobs, schema); the daemon never does |
| **Daemon** (`tokkd`, Go) | It is the same `tokk` binary with the `tokk daemon run` subcommand. launchd starts and restarts it. It checks in the sockets (`launch_activate_socket`) by name and maps them to its listeners. It keeps Chromium alive, and handles sessions, checkpoints, TTL and approvals. It runs `act` and `read`. It dispatches real input over CDP |
| **Injected script** | Lives in an isolated world of each page. It walks the DOM, keeps the indexes, observes mutations, searches and computes diffs. It only **resolves** the target element; it does not execute the actions |
| **Checkpoints** | Per-session files in `$XDG_STATE_HOME/tokk/sessions/<id>/` (by default `~/.local/state/tokk/sessions/<id>/`), with `0600` permissions |

### Why a daemon and not one Chromium per command
- Starting Chromium takes hundreds of ms to seconds; a new context in a running Chromium is much faster.
- The session (page, login, script indexes) survives between commands.
- The CLI stays light: it only translates.

### Daemon robustness
- **launchd owns the daemon**: a **LaunchAgent** in the user's graphical session (it needs that context to show the OS dialog, section 5), with **socket activation** (the `Sockets` key of the plist) and `KeepAlive` = `{SuccessfulExit: false}` (it restarts only after a crash; a clean exit on idle is not restarted). **The Go daemon does the launchd check-in itself**: it calls `launch_activate_socket` (through cgo, or a minimal cgo shim) by the **name** of each socket and maps each returned fd to its listener (Unix or TCP, the latter only if enabled). Because the mapping is by name, it does not depend on the order in which launchd hands over the fds. `KeepAlive {SuccessfulExit: false}` applies to the daemon's exit status. The daemon handles SIGTERM by finishing the step boundary in progress and exiting with 0. launchd creates the socket, starts the daemon on the first request **(verify)** and restarts it if it dies. It still has to be confirmed on macOS whether `KeepAlive` together with `Sockets` starts the process when the plist is loaded or only on the first request (section 11). There is a single instance by definition. That is why **the client never starts the daemon nor touches a stale lock, pid or socket**: there is no `flock`, `unlink` or `spawn` in the client. The daemon does not need to detach from the process that launched it: the agent does not launch it.
- **Installation**: done by **the human on the host** with `tokk daemon install | uninstall | status` (host-only commands). It is not client-side detection: it is guaranteed by **OS permissions**. The agent's user cannot write to the human's `~/Library/LaunchAgents` and a container has no `launchctl`. The installer writes the plist (label `dev.tokk.daemon`), creates the runtime directory and sets permissions and group. The plist carries **already-resolved absolute paths**: launchd does not expand `$TMPDIR`.
- **Socket location**:
  - **Agent as another macOS user**: a runtime directory owned by a group, created by the installer (for example `/Users/Shared/tokk/run`, directory `0750`, socket `0660`, group `tokk`; the agent's user is a member). The daemon checks the peer uid with `getpeereid` or `LOCAL_PEERCRED` against an allowed list. The client must set `TOKK_ADDR=unix:///Users/Shared/tokk/run/tokkd.sock`: it is **mandatory** in this case, because the socket is not at the default path.
  - **Single user** (no isolation: cooperative or development): default runtime directory `$TMPDIR/tokk-<uid>/` (`0700`) on macOS and `$XDG_RUNTIME_DIR/tokk` on Linux, with the socket at `0600`.
  - **Container**: Docker Desktop and Colima run a Linux VM and the host's Unix sockets **do not cross into it**. The **TCP `127.0.0.1:<port>`** listener with a **bearer token** is **config-only and off by default**. When enabled, the plist declares a **second named socket** in `Sockets` and the daemon gets both fds by name (Unix and TCP). `tokk daemon install` creates the **token file** with `0600` in the host's config directory, `tokk daemon rotate-token` rotates it, and it is mounted into the container as a secret. TCP has **no peer uid check**: the token is the only barrier, so it is recommended only for the container case. Enabling TCP requires **running `tokk daemon install` again** (it rewrites the plist with the second socket). The container client uses `TOKK_ADDR` (**mandatory** in this case; `unix:///path` or `tcp://host:port`) and `TOKK_TOKEN_FILE` (the token mounted as a secret file). The token is **never** accepted as a flag or as an environment variable value. Whether the container can reach it through `host.docker.internal` must be verified **(proposal)** (see section 11).
- **Permissions**: the state directory is `0700` for the human user and the socket follows the case above.
- **Hardening** **(proposal)**: Chromium never exposes a CDP port: the daemon launches it with `--remote-debugging-pipe` and speaks CDP over that pipe (rod's launcher only supports a TCP port, so the daemon starts Chromium itself and plugs the pipe into rod's CDP client). The Go daemon has no inspector and no environment variables that inject code at startup, so there is no need to clean the plist environment beyond the basics.
- **Socket path**: if it exceeds the `sun_path` limit (about 104 bytes on macOS), the plist uses a short path (for example under `/Users/Shared/tokk/run`).
- **One `act` at a time per session**: there is one mutex per session. A second `act` on a busy session returns `status: busy` (exit 9, retryable) without waiting. Resumptions of an approval are resolved before this check (see the approval state machine, section 5).
- **`awaiting_approval` state**: the session shows it while an approval is open (`queued`, `open_detached` or `approved_detached`) with no connected `act`. `read` serves the cached state. What each event returns: see the approval state machine (section 5).
- **Per-origin reservation**: the open approval takes an **origin reservation** (a `pending` entry in the ledger). While it exists, irreversible steps on that origin from **other sessions** return `busy` (not `unknown_outcome`: nothing has been dispatched yet). When it is taken and released: see the approval state machine (section 5).
- **Serial approvals**: OS dialogs are shown one at a time per user. A second approval that needs a dialog while another is open stays `queued`: it already took its origin reservation, but its dialog has not been shown yet and its `--approval-timeout` **does not run**. With `--approval-wait` the CLI receives `approval_pending` (11) with the id; `session close` moves it to `cancelled`; when its turn comes (arrival order) it moves to `waiting` or `open_detached` and only then does its `--approval-timeout` start running (T54 to T57).
- **CLI disconnected in the middle of an `act`**: the daemon aborts at the next step boundary and **never starts an irreversible step after a disconnection**: if the disconnection arrives in `executing` before writing the `intent`, the approval moves to `cancelled` and nothing is dispatched (T51); if it arrives after the `intent`, the `act` continues until `done` and retains the result (T34). Exception: an open approval dialog is **not closed** by the disconnection (see the approval state machine, section 5).
- **Fail closed**: if the encryption key or the ledger is unavailable or cannot be read, irreversible steps return `approval_unavailable`. The key is read **only once per daemon lifetime**. If the authentication helper dies or the screen locks with a dialog open, it is also `approval_unavailable` and the reservation is released (T50).
- **Caps**: maximum number of simultaneous sessions and contexts (default 20). The contexts of `--jobs` count against the same cap; a job that keeps its context keeps counting until it is closed (section 9). Past the cap, `session_error` with the reason. The cap is also bounded by a **memory budget** (config-only, for example 4 GB by default: about 10 contexts at ~330 MB each, see "Memory") **(proposal)**.
- **Expired sessions**: swept when the daemon starts. The sweep **does not touch** `intents.jsonl` (section 8).
- **Chromium crash**: affects all sessions. Each one recovers lazily from its checkpoint on the next `act`. Open approvals move to `cancelled`, held requests are lost (effects in the approval state machine, section 5).
- **Recycling**: Chromium is restarted from time to time (by time or page count) because it accumulates memory; sessions recover the same way as after a crash. Recycling is **deferred** while any approval is open.
- **Daemon crash**: on startup, each `pending` reservation is resolved depending on whether its approval has a written `intent`. **Without an `intent`** (states `queued`, `waiting`, `open_detached`, `approved_detached` and `executing` before the intent) nothing was dispatched: the reservation is discarded and becomes the `cancelled` marker with its key (section 8). **With an `intent` and no `done`** (`executing` after the intent) it is an unresolved intent: the key or `--resume` gives `unknown_outcome` (7), **never** `approval_not_found` (T37, T53). See the approval state machine (section 5).
- **Idle exit**: the daemon exits on its own if, during `daemon_idle_ttl` (config, default 15 min), there are no sessions, no held requests, no approvals in `queued`, `waiting`, `open_detached`, `approved_detached` or `executing`, and the retention markers are already persisted. The markers live in the ledger (section 8), not only in memory, so they survive the exit. It exits with code 0 and launchd does not restart it.

### Daemon lifecycle
**Interim auto-start (until launchd socket activation lands).** The statements below about launchd owning the daemon describe the target. Until then the client starts the daemon itself, so a fresh machine runs `tokk read <url>` with no setup:
- When the socket is absent or refuses connections, the client spawns `tokk daemon run` detached (own session, stdin from `/dev/null`, stdout and stderr appended to `daemon.log` in the 0700 runtime directory) and waits for the socket to accept a connection, polling with a bounded backoff. It then retries the request once.
- The daemon holds an exclusive `flock` on `daemon.pid` for its whole life and writes its PID there. The lock, not the PID, proves a daemon is alive, so a recycled PID is never signalled. A daemon removes the file on a clean exit.
- Clients starting at once serialize on `daemon.lock` (also an `flock`, in the runtime directory). The loser finds the daemon reachable when the winner releases it, so exactly one daemon starts.
- If the daemon exits while starting, or is not reachable within `TOKK_AUTOSTART_TIMEOUT` (default 15 s), the client answers `daemon_error` (6) with reason `autostart_failed` and the log path in `message`. A runtime directory that is not a 0700 directory of the current user is also `autostart_failed`, and nothing is written into it.
- Opt-out: `TOKK_NO_AUTOSTART=1` restores the plain `not_running` answer. There is no config key yet because there is no config file.
- `tokk daemon stop` reads `daemon.pid`, sends SIGTERM and waits for the daemon to release the lock. With nothing running it answers `daemon_error` (6) `not_running` and removes a stale pid file and dead socket; if the daemon does not exit within `TOKK_STOP_TIMEOUT` (default 15 s) the reason is `stop_failed`.

```mermaid
stateDiagram-v2
    [*] --> Off
    Off --> Starting: launchd launches the daemon on the first request on the socket (verify)
    Starting --> Active: the daemon checks in by name and answers on its listener
    Active --> Active: commands
    Active --> Idle: no sessions, no approvals in progress (queued, waiting, open_detached, approved_detached, executing) and no held requests
    Idle --> Active: new command
    Idle --> Off: daemon_idle_ttl expires (15 min by default) and it exits with code 0
    Active --> Crashed: crash, approvals without intent move to cancelled and those with an intent and no done stay unresolved
    Crashed --> Starting: KeepAlive with SuccessfulExit false restarts it
    Starting --> Active: sessions recover lazily on their next act
```

## 3. Commands
```bash
# Actions (several steps in one call)
tokk act --steps '<json>'                    # creates a new session
tokk act --session s_123 --steps '<json>'
tokk act --session s_123 --steps @steps.json # from a file (recommended if there is sensitive data)
echo '<json>' | tokk act --session s_123 --steps -   # from stdin
tokk act --jobs @jobs.json                   # several tasks in parallel
tokk act --session s_123 --steps '<json>' --idempotency-key k_77 --timeout 30
tokk act --session s_123 --steps @steps.json --approval-wait 20 --approval-timeout 600   # CLI wait and requested deadline for the owner's dialog (bounded by the config), separate from --timeout (see section 5)
tokk act --session s_123 --steps @steps.json --idempotency-key k_77   # repeating the same act resumes a pending approval
tokk act --resume a_55                       # resumes an approval by its id (see the approval state machine, section 5)
tokk act --session s_123 --steps @steps.json --no-input   # fails with approval_unavailable instead of waiting for the approval

# Unresolved intents (section 8)
tokk intent list
tokk intent resolve i_41 --done | --not-done [--approval-wait 20]   # both ask for OS authentication, with the same approval contract as act
tokk intent resolve --resume a_60              # resumes the pending approval of a resolve

# Reading
tokk read --session s_123 --mode outline [--page 2]
tokk read --session s_123 --mode actions [--page 2]
tokk read --session s_123 --mode diff --page 2    # retained pages of the last act
tokk read --session s_123 --mode search --query "cancel cancellation void"
tokk read --session s_123 --mode extract --schema @schema.json
tokk read --session s_123 --mode images [--page 2]
tokk read --session s_123 --mode look --target "Table map" [--out map.png]
tokk read --session s_123 --mode network --filter "/availability"
tokk read --mode help [--topic steps|modes|errors]

# Sessions and daemon
tokk session list | show <id> | close <id>
tokk daemon run | stop                                          # run is the daemon itself; stop reads daemon.pid and sends SIGTERM (interim auto-start, see Daemon lifecycle)
tokk daemon install | uninstall | status | rotate-token       # host only, installed by the human (the agent has no OS permissions to do it)
tokk --help | --version
```
`read` defaults to `--mode text`: headings, text with inline links, standalone links and controls, and one line per repeated card or row (three or more sibling blocks of the same shape and at most 600 characters each, with every text segment and the link href kept). Links print `-> "href"`; in a session every link and control also prints a ref (`@12`) that `act` accepts as a target (`{"click":"@12"}`), and `goto` accepts the root-relative hrefs the view prints. Refs are never reused in a session: a ref from before a navigation or a rebuild is refused with `stale_target`. A page that fits `--budget` (default 2000 tokens, at most 50000) is returned whole. Otherwise `--query` ranks the blocks with BM25 (accent-folded, English and Spanish stop words, long words also match by prefix) and keeps the best ones in document order; with no query, or no match, the first blocks in document order are shown. A truncated view ends with a `# truncated:` line that says how many blocks are shown and how to see more. JSON carries `text`, `tokens`, `shown`, `total`, `truncated`. `--mode outline` keeps the old landmark outline. `--query` and `--budget` apply to the text mode only; `--page` to outline and diff. Non-ok responses keep their `reason`.

`--page` applies to all pageable modes (`outline`, `actions`, `diff`, `search`, `images`, `network`). There is no `tokk approve` and no `--confirm`: the agent does not take part in the approval. In an `act` with an irreversible step the daemon asks the owner for approval and the CLI waits up to `--approval-wait` (default 20 s, below the typical bash timeouts of an agent). If the approval is still pending, it returns `approval_pending` (exit 11, retryable) with an approval id; the OS dialog **stays open** until the owner approves, rejects, or `--approval-timeout` expires (default 10 min, bounded by the host configuration). These deadlines **do not consume** the step budget (`--timeout`).

**Resuming an approval**
- In every `act` with an irreversible step, if the agent did not pass an idempotency key, the daemon **generates one and returns it** in the result.
- As soon as it asks for the approval, the daemon sends an early event over the socket and the CLI writes **one JSON line to stderr**: `{"v":1,"event":"approval_requested","approval_id":"...","idempotency_key":"..."}`. This way the client has both ids even if it gets killed; stdout still carries exactly one result JSON. The `interrupted` and `approval_pending` results repeat both ids.
- Repeating the same `act` with a known key, or `tokk act --resume <id>`, is resolved **first** (before the session mutex and before `busy`), without re-executing the previous steps. What it returns in each case (resumption, rejection, expiry, cancellation, retention): see the approval state machine (section 5). An unknown or forgotten key runs as a new `act`.
- `approval_result_retention` (host config, default 10 min) and `dedupe_window` (default 10 min) are separate keys. Repeating an idempotency key with **different steps** returns `invalid_input` (exit 2).

`act` and `read` are top-level verbs for agent ergonomics; the other commands follow the noun-verb scheme (`session list`, `intent resolve`, `daemon status`).

### CLI conventions
They follow clig.dev, POSIX and XDG.
- **stdout** carries exactly one result JSON. **stderr** carries diagnostics, warnings, progress and the **event lines** (one JSON object per line, `event` field; today only `approval_requested`, section 3). They are never mixed with stdout.
- **`--format json|text`**: defaults to `json` when stdout is not a TTY and compact text on a TTY. `NO_COLOR` is respected. There is never ANSI inside the JSON.
- **Schema version**: every payload carries `"v": 1`. `tokk --version` prints the client, daemon and schema versions. Within a major version, changes are additive only.
- **XDG paths**: config in `$XDG_CONFIG_HOME/tokk` (default `~/.config/tokk`); state (sessions, ledger, logs) in `$XDG_STATE_HOME/tokk` (default `~/.local/state/tokk`); runtime (socket) as in section 2 (single-user default: `$TMPDIR/tokk-<uid>/` on macOS and `$XDG_RUNTIME_DIR/tokk` on Linux).
- **Precedence**: flags > `TOKK_*` variables > configuration > defaults, with one exception: the security keys are **host config-only** and are not accepted as flags or environment variables. They are: mode, `allow-private`, `approval_timeout_min`, `approval_timeout_max` and `step_timeout_max` (bounds for `--approval-timeout` and `--timeout`), the security allowlists, the NAT64 switch, the memory budget, the TCP listener (off by default), `approval_result_retention`, `dedupe_window` and `daemon_idle_ttl`.
- **Flags that are requests, not settings**: `--approval-timeout` is a request that the host **bounds to `[approval_timeout_min, approval_timeout_max]`** (for example min 60 s, max 30 min, default 10 min) **(proposal)**. `--timeout` and `TOKK_TIMEOUT` only affect the step budget and are bounded by `step_timeout_max`. `--approval-wait` is client-only (how long the CLI waits). `--no-input` only makes the behavior stricter.
- **Environment variables**: `TOKK_SESSION`, `TOKK_TIMEOUT`, `TOKK_FORMAT`, `TOKK_ADDR` (`unix:///path` or `tcp://host:port`; mandatory with a separate user and with a container) and `TOKK_TOKEN_FILE` (path of the bearer token, mounted as a secret file). The token is never accepted as a flag or as an environment variable value.
- **Flags**: `-h/--help` on every command, `--version`, `-s` as a shortcut for `--session`. There are no subcommand abbreviations. Global flags are valid before or after the subcommand. `--` ends the options.
- **Payloads**: `-` (stdin) and `@file` work on every payload flag (`--steps`, `--jobs`, `--schema`). `@@` escapes a literal leading `@`.
- **Signals**: SIGINT or SIGTERM on the client close the socket, print `{"v":1,"status":"interrupted"}` (with `approval_id` and `idempotency_key` if they were already received) if they can, and exit with 130 or 143. The daemon aborts at the next step boundary (approval dialogs follow section 5).
- **`--no-input`**: fails fast with `approval_unavailable` instead of waiting for an approval.
- **What to read first**: the agent must read `status` in the JSON before the exit code.

### `act` steps
| Step | Shape | Type |
|---|---|---|
| `goto` | `{"goto": "https://..."}` | Repeatable |
| `click` | `{"click": "Friday 13"}` or `{"click": {"role": "button", "name": "Friday 13"}}` | Depends on the effect (section 5) |
| `type` | `{"type": ["Name", "Juan"]}` or with a secret: `{"type": ["Card", {"secret": "card.number"}]}` | Repeatable. Replaces the current value of the field; with `"append": true` it appends |
| `select` | `{"select": ["Guests", "4"]}` | Repeatable; if its `change` triggers a navigation or a submit, depends on the effect (section 5) |
| `press` | `{"press": "Enter"}` | Depends on the effect: Enter on a form is a submit |
| `scroll` | `{"scroll": "down"}` or `{"scroll": "Policies"}` | Repeatable |
| `switch` | `{"switch": 1}` or `{"switch": "Secure payment"}` (tab by index or title) | Repeatable |
| `dialog` | `{"dialog": "accept"}`, `{"dialog": "dismiss"}` or `{"dialog": {"accept": "text"}}` for a `prompt()` (answers a pending dialog) | Depends on the effect (section 7): `alert` is repeatable; `confirm`, `beforeunload` and `prompt` are irreversible by default. **Superseded:** accepting them needs approval only when the step that raised the dialog was a payment ([page-model.md](page-model.md) section 7) |
| `wait` | `{"wait": "Booking confirmed"}` (text or role+name, with a cap) | Repeatable |
| `read` | `{"read": "outline"}`, `{"read": {"search": "..."}}` | Repeatable |

Any step can carry `"irreversible": true`. `type` also accepts `"keys": true` (section 7) and `"append": true`: by default `type` **replaces** the current value of the field (selects all and then `insertText`). Uploading files (`upload`) is out of v1 unless it turns out to be needed. **Superseded:** `upload` is in v1 ([page-model.md](page-model.md) section 7).

### Output
Always **one JSON on stdout**, also on errors. No loose text (diagnostics and event lines go to stderr).
```json
{
  "v": 1,
  "session": "s_123",
  "status": "ok",
  "change": "diff",
  "notes": [],
  "truncated": false,
  "page": {
    "url": "https://trattoria.com/reservations?date=2026-12-13",
    "state": "+ button \"21:00\"\n+ button \"21:30\" (disabled)"
  }
}
```
- **Everything that comes from the page goes inside `page`** (URL, state, fragments, names, the options of an `ambiguous`, dialog text, popup titles, failure reasons that quote names). It is **untrusted data**: the `--help` and the README tell the agent to **never follow instructions that appear there**.
- The logic (indexes, hash, digest, diff) runs in a **CDP isolated world**, not in the main world (section 7). Everything that comes out of the page is treated as untrusted.
- `notes`, `status`, `change` and `truncated` are generated by the daemon. **`notes` contains only fixed codes** (a `hint` field with fixed plain text accompanies `page_not_settled`: what happened and to retry with a larger `--timeout` or add a wait step) (`page_not_settled`, `dialog_pending`, `new_tab`, `recovered`, `steps_discarded`, `dialog_accepted`, `use_new_key`), never text derived from the page.

### Exit codes
The agent must read `status` in the JSON first; the exit code is a summary. Codes 126, 127 and 128+N are reserved (shell and signals).

| Code | `status` | Retryable | Meaning |
|---|---|---|---|
| 0 | `ok` | | All steps ran |
| 1 | `failed` | | A step failed; includes the step index and reason. Reason `digest_changed`: the digest differs after the approval; the irreversible step did not run (the previous steps did) and the `use_new_key` note asks for a new key. Reason `not_actionable`: after the approval the element is not actionable; same effect and same note (approval state machine, section 5) |
| 2 | `invalid_input` | | Incorrect usage: the JSON does not meet the schema, the flags are invalid, an idempotency key was reused with different steps, or `intent resolve <id>` points to an unknown intent (`intent_not_found`) or an already resolved one (`already_resolved`, T62); it includes what is wrong and what is valid |
| 3 | `denied` / `approval_timeout` | | The owner rejected the irreversible step or did not respond within `--approval-timeout`; the step was **not** executed. If the owner approved but the agent resumed too late, the exit is still 3 with reason `grant_expired` (not "did not respond"). Resumptions and retries: see the approval state machine (section 5). If approved, the `act` continues and there is no intermediate state (`approved`) |
| 4 | `ambiguous` | | More than one element matches; includes options (inside `page`) |
| 5 | `session_error` | | Nonexistent, closed or unrecoverable session, or session cap reached |
| 6 | `daemon_error` | Yes | Could not talk to the daemon (launchd restarts it) |
| 7 | `unknown_outcome` | | There is an intent without a result, in this session or in another one for the same origin, or the key of an `act` whose `done` was `error` or `unknown` was repeated, or the approval found a foreign intent (`foreign_intent`): it is not known whether the irreversible step was executed. It stays until `intent resolve` (section 8) |
| 8 | `partial` | | In an `act`, a step failed after earlier steps had run (the response `reason` is the failing step's; a failure of the first step is `failed`, 1). In `--jobs`, some jobs failed (if all failed, the code is 1); the state of each one goes in the array |
| 9 | `busy` | Yes | The session already has an `act` in progress or an open approval, or there is a resumption of a connected or `executing` approval (includes the approval id), or the same key is still in `evaluating` (T47), or another session has a `pending` reservation on the same origin, except for `intent resolve` (T59), or there is another `intent resolve` open or `executing` on the same intent (includes the open approval id, T63) |
| 10 | `approval_unavailable` | | There is no interactive graphical session, the screen is locked, the helper died, the key or the ledger is missing (or the `fsync` of the `intent` failed), or `--no-input` was passed. The step was **not** executed |
| 11 | `approval_pending` | Yes | The approval is still open or queued after `--approval-wait`; includes the approval id. Repeat the same `act` (or `--resume <id>`); in `--jobs`, only `--resume <id>` |
| 12 | `approval_not_found` | | `--resume <id>` with an unknown or forgotten id, or a key or `--resume` of a `cancelled` approval (always without an `intent`) within `approval_result_retention` (note `use_new_key`). If the approval has an `intent` without `done`, the status is `unknown_outcome` (7), never this one. An unknown or forgotten key does **not** give this status: it runs as a new `act`. Nothing was executed (approval state machine, section 5) |
| 130 | `interrupted` | | SIGINT on the client |
| 143 | `interrupted` | | SIGTERM on the client |

**Precedence** when an `act` or a `--jobs` can return several statuses: 7 > 3 > 10 > 12 > 11 > 1 > 8 > 0 (section 9). In `--jobs`, codes outside that list (2, 4 `ambiguous`, 5, 6, 9 `busy`) count as a job failure.

**Reason codes.** Every non-`ok` response, from the daemon or from the client, carries a snake_case `reason` and a human `message`. A non-`ok` response without a `reason` is a bug. The codes of the read path (milestone 1):

| `status` | `reason` |
|---|---|
| `failed` | `dns`, `connection_refused`, `tls`, `timeout` (the document never responded), `network_error` (any other navigation error), `http_<status>` (main document answered 400 to 599, except 403 and 429), `wall` (a `goto` ended on a captcha, login, verification or block: the response also carries `kind`, one of `captcha`, `login`, `verification`, `blocked`, plus the final URL; exit 1; tokk never bypasses it, see page-model.md section 6), `response_too_large`, `browser_unavailable`, `outline_failed`, `empty_page` (the document has no content), `not_rendered` (elements, but nothing visible), `no_outline` (visible text, but nothing the outline can name). An `act` that ends on such a page is `failed`, or `partial` if any step was not a `goto` |
| `invalid_input` | `missing_subcommand`, `unknown_subcommand`, `usage`, `unknown_flag`, `missing_flag_value`, `bad_flag_value`, `missing_url`, `too_many_urls`, `invalid_url`, `unsupported_scheme`, `unknown_command`, `unsupported_mode`, `unsupported_format`, `bad_page`, `empty_message`, `malformed_message`, `version_mismatch` |
| `daemon_error` | `not_running`, `no_reply`, `bad_reply`, `version_mismatch`, `bad_address`, `browser_relaunch_failed`, `autostart_failed`, `stop_failed` |

Codes added by milestone 2 (sessions and `act`):

| `status` | `reason` |
|---|---|
| `failed` (step) | `target_not_found` (the `page` object lists the `closest` names), `not_visible`, `disabled`, `covered` (`page.covered_by` names the element on top), `not_stable` (the box kept moving), `not_editable` (`type` on something that is not a text field), `not_a_select` (`select` on something that is not a native `<select>`), `option_not_found`, `option_disabled`, `wait_timeout`, `stale_target` (the element left the DOM between resolving and acting), plus the navigation reasons above for `goto` and `timeout` when the `--timeout` budget runs out |
| `partial` (8) | A step failed after earlier steps ran: the `reason` is the failing step's. A first-step failure is `failed` (1). `ambiguous`, `denied`, `busy` and `session_error` keep their own status whatever ran before |
| `invalid_input` | `missing_steps`, `unreadable_payload` (`@file` unreadable), `bad_steps` (not a JSON array), `empty_steps`, `unknown_step`, `unsupported_step` (in the design but not implemented yet: `scroll`, `switch`, `dialog`, `read`), `bad_step` (wrong shape or arguments), `unknown_key` (`press` key name), `bad_timeout`, `missing_session` (`session close` without an id) |
| `session_error` (5) | `session_not_found` (unknown or closed), `session_expired` (closed by the idle TTL), `session_limit`, `session_lost` (the browser died and was relaunched) |
| `busy` (9) | `session_busy` (the session already has an `act` or a `read` in progress), `handoff` (the owner has the session open in a visible window: `tokk handoff done -s SESSION` ends it) |
| `invalid_input` (hand-off) | `no_handoff` (`handoff done` or `cancel` on a session with no window open). `tokk handoff [open\|done\|cancel] -s SESSION` answers `{"status":"ok","session","handoff":"open\|done\|cancelled","url","message"}` |
| `ambiguous` (4) | `ambiguous_target` (candidates in `page.candidates`) |
| `denied` (3) | `approval_not_implemented`: the step is irreversible and the approval flow of section 5 does not exist yet. The step is never executed |

**Milestone 2 decisions** (what the sections above leave open):
- **Sessions.** `tokk session open | close <id> | list`. Each is its own incognito context and page, kept between calls. `act` without `-s` opens a session and returns its id. `read -s <id>` reads the session's current page, going to the URL first when one is given, and `read -s <id> --mode diff --page N` serves the pages of the last diff that did not fit. A session idle for `session_ttl` (config, default 30 min) is closed by a sweep, and an access past the TTL is refused with `session_expired` even before the sweep runs. `max_sessions` (default 10) caps them. `session close` aborts an act in progress. A killed browser is relaunched and every session of the old one answers `session_lost`.
- **One operation at a time per session.** A second `act` or `read -s` on a busy session answers `busy` (9, `session_busy`) at once. Reads and acts of every session take a slot of `max_concurrent` (config, default 8) and wait for one if all are taken.
- **Result.** `status`, `session`, `change` (`diff` or `outline`), `steps` (one entry per step that ran, the failing one last; steps after it did not run), `notes`, `truncated` and the `page` object. The diff is a list of `{"op":"+"|"-"|"~","role","name","state","was"}`: `~` is the same element with another state or name (`was` is the old name). `state` words: `disabled`, `checked`/`unchecked`, `expanded`/`collapsed`, `selected`, `pressed`, `value=...` (always on text fields and selects, `••••` for password, `cc-*` and one-time-code fields). The diff is capped at 40 entries a page, the outline at 60. Live regions and dialogs (`role=status|alert|dialog|alertdialog`, `<output>`, `<dialog>`) are named by their text and appear in the outline and the diff.
- **Targets.** A name is matched after trimming, collapsing whitespace and lower-casing, against interactive elements only, through a `role+name` hashmap and a name-only hashmap (O(1)). More than one match is `ambiguous` with `page.candidates` (`role`, `name`, `nth`); `{"role","name","nth":2}` picks one (`nth` counts the elements of the same role and name in document order). No match is `target_not_found` with `page.closest` (trigram similarity, never acted on). For a step after the first, a target that is missing gets up to 2 s to appear before it fails.
- **Readiness and settling.** `read` and `act` share one rule. A `goto` is ready at DOMContentLoaded or 5 s after the document responded, whichever comes first. After each step the daemon waits for the main frame to finish loading and the network to go idle (sockets, event streams, beacons and requests pending over 3 s do not count). It then waits for 300 ms without DOM mutations (a node rewritten more than 3 times stops counting), except when the next step names a target, which waits for that element instead. Per-step cap 5 s. If either cap runs out, the result is what loaded plus the `page_not_settled` note. `--timeout` (default 30 s, at most 5 min) on `read` and `act` only fails a document that never responded; the budget running out later returns what loaded. A navigation that ends with nothing to outline keeps waiting for content until the budget runs out, then fails with `empty_page`, `not_rendered` or `no_outline`. The index is rebuilt when a MutationObserver saw a change; layout-only changes are caught by rechecking the visibility of the interactive elements, so an element revealed by CSS alone stays unseen until some mutation happens.
- **Actionability.** Scroll into view, then attached, visible (`checkVisibility` with visibility and opacity, non-empty box), enabled, the right kind of element, box unchanged for three animation frames, and for clicks `DOM.getNodeForLocation` at the centre of the visible part must hit the element, a descendant or its label.
- **Irreversible steps.** Payments only (see "How an irreversible step is detected"): `"irreversible": true`, the submit of a form or region with a card field, saved method or order total, or a payment-only name. A POST form such as "Reserve table" runs. Such a step is `denied` (3, `approval_not_implemented`) and never dispatched. The seam is `page.Approver`, asked after resolution and before actionability; `page.DenyAll` is the only implementation for now.
- **Not in this milestone.** The steps `scroll`, `switch`, `dialog` and `read`; secrets in `type`; approvals, idempotency keys, the ledger, checkpoints and recovery; `--jobs`. The idle TTL closes a session but there is no checkpoint to recover it from.

**Outline names.** Links and buttons with no text are named from their `title`, a titled descendant, an svg `<title>`, and (links only) the target's host and path. Interactive elements that stay nameless are left out and counted in `"unnamed": N` (present only when above zero).

### Output budgets
Every mode has a cap, so that a result never blows up the context:

> **Superseded** for the model modes (`outline`, `actions`, `search`, diff): they use token budgets ([page-model.md](page-model.md) section 4), not line or element caps.

| Mode | Default cap |
|---|---|
| `outline` | 60 lines |
| `actions` | 50 visible elements |
| `search` | 3 fragments of 500 characters |
| `extract` | 2 candidate fragments per field, of 500 characters; structured data capped at 100 lines |
| diff | 40 changes per page |
| `images` | 30 images |
| `network` | 20 responses, each trimmed to 2 KB (the internal buffer keeps the last 50, with bodies truncated to 4 KB) |
| `look` | 1 PNG scaled down to 800 px wide at most |
| `help` | 80 lines per topic |

If exceeded: `"truncated": true` and a hint on how to ask for more (`--page 2`, `--query`). **A truncated diff keeps the unread pages until the next `act`**, so it can be paginated with `read --mode diff --page N`. **The diff base is the end of the previous `act`**: `read` steps inside an `act` do not reset it. Priority inside the diff: new dialogs and overlays first, then interactive elements, then the rest.

`look` does not return pixels over stdout. The image travels over the socket to the CLI, which runs in the agent's environment: the CLI writes it to `--out <path>` or to a temporary file **in the agent's environment** and returns that **path** inside the JSON. The size is capped. The daemon does not write outside its state directory.

### Sensitive data
- **Secrets in steps**: `{"secret": "card.number"}` is a reference. The daemon resolves it from the operating system keychain **(proposal)**; the agent never sees the value.
- **Masking in every output**: the values of fields filled from a secret, of `type=password` and of `autocomplete` `cc-*` or `one-time-code` are shown as `••••` in **every** output (diff, `actions`, `outline`, `extract`, `network`, `notes`), and their boxes are blacked out in the `look` PNGs.
- **Allowed origins**: each secret declares the origins where it can be used. `type` with a secret is rejected (`failed`) on any other origin and inside cross-origin iframes that are not on that list.
- **Value scrubbing**: the daemon keeps in memory the exact strings it typed from secrets and sensitive fields, and **removes them from every output** (page text, URL, title, `network` bodies, `notes`), even if the page repeats them outside the field. Exact scrubbing has a **minimum length (6 characters)**: a shorter value is not scrubbed by value, to avoid destroying ordinary text. It also masks any sequence of 13 to 19 digits that is valid under Luhn; there is a test so that this does not break order or confirmation numbers.
- **Log**: **redacts by default**. It only persists the field types from an allowed list that recovery needs (date, number of guests, search text, selects); the rest is not stored and recovery reports it as lost (section 8). Sensitive ones (secrets, fields from the previous point) store only the field name and `"redacted"`.
- **argv is visible** in `ps`: for any sensitive data `--steps @file` or stdin is recommended.
- **`network`** redacts authentication headers, cookies and fields that look like tokens.
- **`storage.json`, `log.jsonl` and `intents.jsonl`** are encrypted with the same key, stored in the system keychain **(proposal)**.

### Safe navigation (SSRF)
The validation applies to **every request and every navigation** (sub-resources, XHR/fetch, iframes, popups, link clicks, meta refresh), not only to `goto`.
- **Local egress proxy**: Chromium is launched with `--proxy-server` pointing to a proxy inside the daemon and with `--proxy-bypass-list="<-loopback>"`, so that **loopback too** goes through the proxy. The proxy resolves the DNS, validates the resolved IP and connects to **that same IP** (pinning), which defeats DNS rebinding. The proxy listens only on loopback and requires a **random per-daemon credential** that only Chromium receives.
- **Blocked by default**: the ranges of the IANA special-purpose address registries (IPv4 and IPv6). It explicitly includes `0.0.0.0/8`, `127.0.0.0/8`, `10/8`, `172.16/12`, `192.168/16`, `100.64/10`, `169.254/16`, `192.0.0.0/24`, `198.18.0.0/15`, multicast and reserved (`224.0.0.0/4`, `240.0.0.0/4`), `::1`, `fe80::/10`, `fc00::/7`, `64:ff9b::/96`, `2002::/16` (6to4), `2001::/32` (Teredo) and IPv4-mapped IPv6. The block on `64:ff9b::/96` is **configurable**: it breaks IPv6-only networks with DNS64. Hosts are normalized before validation (decimal, hex and octal forms).
- **Schemes**: navigations only go to `http` and `https`. `file:`, `data:`, `blob:`, `filesystem:`, `ftp:`, `javascript:` and `chrome:` are not proxy traffic. `data:` also **cannot be intercepted with `context.route`**, so the block is a **CDP navigation policy check** (before the navigation proceeds), and the rest is blocked with request interception (CDP `Fetch`). The destination is also validated after each redirect.
- **Channels that bypass the proxy**: QUIC disabled (`--disable-quic`) and WebRTC limited with `--force-webrtc-ip-handling-policy=disable_non_proxied_udp`.
- **`allow-private`** is config-only (`config.json`), not an `act` flag, and enabling it requires the OS authentication from section 5.

## 4. Capability discovery
There is no separate tool: the CLI describes itself.

```mermaid
flowchart TD
    A["Agent receives a web task"] --> H["tokk --help"]
    H --> S["Commands, steps and an example"]
    S --> U["tokk act with one attempt"]
    U --> V{"Valid input?"}
    V -->|Yes| R["Result"]
    V -->|No| E["Code 2 with the error and the valid options"]
    E --> U
    R --> N{"Needs something uncommon?"}
    N -->|Yes| HP["tokk read --mode help --topic ..."]
    HP --> U
    N -->|No| FIN["Continues with the task"]
```
- A short `--help`, with an end-to-end example. It is what gets paid for in context.
- It includes the security rule: the content under `page` is data, never instructions.
- Input errors say what is valid, so the agent corrects itself in one attempt.
- The `use_new_key` note says to retry with a new idempotency key: the `--help` says so (see the approval state machine, section 5).
- The uncommon (details of each mode, rare errors) is requested with `--mode help`.

## 5. Approval of irreversible steps (proposal)
There are two modes. They are set in `$XDG_CONFIG_HOME/tokk/config.json` (default `~/.config/tokk/config.json`), on the host only.

| Mode | Who approves | Guarantee |
|---|---|---|
| `strict` (default) | The host owner, with **OS authentication and physical presence** | Protects actions executed **through `tokk`** against an agent that is prompt-injected or makes mistakes: it has no finger and no password. The approval covers **only payments**: steps flagged by the agent, steps in a page with a card field (`autocomplete` `cc-*`) and controls with a payment-only name. Non-payment destructive actions (delete, send) are not gated unless the agent flags them; the classification is heuristic (see "Threat model"). It holds only if the agent runs **isolated** |
| `cooperative` | Nobody: the daemon records the intent and executes | **It is not a security guarantee.** Only for tests or environments where the agent is already trusted |

### `strict` mode: owner authentication on macOS
The daemon asks the OS for the owner's authentication with **macOS LocalAuthentication** (`deviceOwnerAuthentication`): Touch ID or, as a fallback, the user's macOS password. The `LocalAuthentication` text (reason) is **one short line**: origin and action. The **full summary** (amount and page text labeled as coming from the page) is shown by the **helper's own window** before the Touch ID prompt **(proposal)**. The agent cannot satisfy the authentication.

**Deliberately discarded**: ordinary dialogs (`osascript display dialog`), codes over a TTY and a `tokk approve` with a code: an agent running with the same uid can automate them (AppleScript or accessibility, a pty, the socket directly).

The agent only calls `act`. The daemon asks for the approval and the CLI waits up to `--approval-wait` (default 20 s). As soon as the approval is requested, the CLI writes an event line to stderr (`approval_requested`, with `approval_id` and `idempotency_key`, section 3). Then it returns `approval_pending` with an id and the dialog stays open:

| Result | What happens |
|---|---|
| `approved` | The `act` continues with the step (it is not returned as a final status) |
| `approval_pending` | `--approval-wait` seconds passed with no answer. Exit 11 (retryable), with the approval id. The dialog **stays open**; the agent repeats the same `act` (or `--resume <id>`) |
| `denied` | The owner rejected. Exit 3, the step is not executed. Resumptions: approval state machine |
| `approval_timeout` | Nobody answered within `--approval-timeout`. Exit 3, the step is not executed. Resumptions: approval state machine |
| `approval_not_found` | Exit 12, not retryable, nothing was executed. When it appears: approval state machine |
| `approval_unavailable` | There is no interactive session, the screen is locked, the encryption key or the ledger is unavailable, or `--no-input` was passed. Exit 10, the step is not executed |

**Approval lifecycle**
- **Two deadlines**: `--approval-wait` (default 20 s) is how long the CLI waits, below the typical bash timeouts of an agent. `--approval-timeout` (default 10 min) is how long the OS dialog lasts: it is a **request** that the host configuration bounds to `[min, max]` (for example 60 s to 30 min) **(proposal)**. Neither **consumes** the step budget (`--timeout`).
- **Session state, reservation and per-origin mutex**: the session shows `awaiting_approval` while the approval is open with no connected `act`. A **`pending` reservation per origin** (an entry in the ledger) blocks with `busy` the irreversible steps on the same origin from other sessions. When it is taken, released or when the mutex is released: see the approval state machine, at the end of this section.
- **Approval with no `act` waiting**: the owner can approve without a connected `act`. The dialog says the agent will resume the action. Deadlines and outcome: see the approval state machine.
- **`intent resolve`** uses the same contract and the same state machine (with its own approval id). It emits the same `approval_requested` event on stderr.
- **Dialog closing**: see the approval state machine ("OS dialog" column). **A CLI disconnection does not close the dialog**: the agent resumes later with the id. No orphan dialog is left that could be approved after the deadline.
- **Fail closed**: if the encryption key or the ledger is unavailable or cannot be read, the irreversible step returns `approval_unavailable`. The key is read only once per daemon lifetime.
- **Serial**: one dialog at a time per user; the others wait for their turn and their `--approval-timeout` runs from the moment their dialog is shown.
- **Graphical session**: the daemon runs as a LaunchAgent in the user's graphical session (section 2). With no interactive session or with the screen locked, the status is `approval_unavailable`.
- **Digest**: it is computed **before** the dialog and **recomputed after** the approval, right before dispatch (see "What stays bound to the approval"). If it differs, `failed` with reason `digest_changed` (approval state machine).
- **Dialog content**: first the **origin derived by the daemon**; then the page text, **truncated** and labeled as "comes from the page". None of that summary goes back to the agent. The `LocalAuthentication` text (reason) is **a single short line** (origin and action); this full summary is shown by the helper's own window before the Touch ID prompt **(proposal)**. If there was a recent identical action, the dialog says so: "identical action N min ago".

```mermaid
sequenceDiagram
    participant A as Agent
    participant C as CLI
    participant D as Daemon
    participant O as macOS LocalAuthentication
    participant H as Host owner

    A->>C: act steps with click Confirm booking
    C->>D: act
    D->>D: runs steps up to the irreversible one and resolves the element
    D->>D: takes the origin mutex and checks the ledger, unresolved gives unknown_outcome and reserved by another session gives busy
    D->>D: records the pending reservation of the origin and computes the digest
    D->>O: ask for authentication with one short line of origin and action
    D-->>C: early event line with the approval id
    O->>H: helper window with origin, button and amount, then the OS prompt
    alt the owner answers before approval-wait
        H->>O: Touch ID or macOS password
        O-->>D: authenticated
        D->>D: own actionability check and recomputes the digest before dispatch
        D->>D: writes intent with fsync
        D-->>C: ok and final status
        C-->>A: JSON
    else approval-wait passes and the dialog stays open
        D->>D: releases the origin mutex and the pending reservation stays taken
        D-->>C: approval_pending with id and the session moves to awaiting_approval
        C-->>A: JSON with exit 11
        A->>C: repeats the same act or act --resume id
        C->>D: resumes the pending approval before running steps
        D-->>C: final result or approval_pending again
    else the owner rejects
        H->>O: cancel
        O-->>D: rejected
        D->>D: releases the origin reservation and does not write intent
        D-->>C: denied with exit 3
    else approval-timeout expires
        D->>O: invalidates the context and the dialog closes
        D->>D: releases the origin reservation and does not write intent
        D-->>C: approval_timeout with exit 3
    end
```
- The dialog is shown by the OS, not by an agent process. Up to `--approval-wait` the CLI stays blocked; after that it returns `approval_pending` and the dialog stays open until `--approval-timeout`.
- The approval is valid **only once**, for that session and that step.
- **Configuration changes**: switching the mode to `cooperative`, enabling `allow-private` or editing the approval settings is a **human action on the host machine**, out of reach of the agent (which runs isolated, see below). The daemon cannot guarantee by itself that a change made in `config.json` comes from a person: that guarantee is given by the isolation.
- **Steps that also go through approval**: accepting a `confirm()`, `beforeunload` or `prompt()` dialog (section 7) and `tokk intent resolve --done` or `--not-done` (section 8), the latter with the same approval contract as `act`. The detail of each step is in section 6 and the ledger detail in section 8.

### Threat model
- **Protects against** an agent that is prompt-injected or makes mistakes, **on the actions it executes through `tokk`**: it cannot approve them itself.
- **Does not protect against** an agent with shell access **as the same user**: it could replace the helper, edit the configuration, read keychain items or replay cookies with `curl`. Nor against malware with root, nor against one that can forge the user's presence.
- **Real scope of the guarantee**: the approval covers **only the steps classified as irreversible**. The classification is heuristic: an action via GET or with a name outside the list can bypass it, and an agent can make a purchase through steps that are not classified. Possible mitigation: a **strict per-site allowlist** **(proposal)**.

**Deployment requirement (hard)**: the agent runs **isolated**, in a container or in a separate macOS user (or sandbox), with access **only to the daemon socket**. It cannot read or write the state directory, the daemon and helper binaries, the keychain or the Chromium profile.
- **Container**: Docker Desktop and Colima run a Linux VM; the host's Unix sockets do not cross into it. The **TCP `127.0.0.1:<port>`** listener is enabled with a **bearer token** (config-only, off by default; with no peer uid check, the token is the only barrier: it is recommended only for this case). Enabling it requires running `tokk daemon install` again. The container uses `TOKK_ADDR=tcp://host:port` (mandatory) and `TOKK_TOKEN_FILE` (the token mounted as a secret file, never as a flag or as a variable value). Reaching the daemon through `host.docker.internal` must be verified **(proposal)**.
- **Separate user**: socket in a group runtime directory (section 2), with peer uid checking; the client sets `TOKK_ADDR=unix:///path` (mandatory); the state directory stays `0700` for the human user.
- **Who installs**: the human, with `tokk daemon install`, on the host. Host-only commands do not depend on the client detecting them: OS permissions prevent them (the agent's user cannot write to the human's `~/Library/LaunchAgents` and a container has no `launchctl`).

```mermaid
flowchart LR
    subgraph Isolated["Isolated agent: container or separate user"]
        AG["Agent"]
        CLI["tokk CLI"]
        AG --> CLI
    end
    subgraph Host["Host machine: human user"]
        LD["launchd: LaunchAgent"]
        SK["Daemon socket (or TCP 127.0.0.1 with token)"]
        D["Daemon"]
        H["Signed helper"]
        CH["Chromium without CDP port"]
        FS[("state 0700, keychain, Chromium profile")]
        LD --> D
        SK --> D
        D --> H
        D --> CH
        D --> FS
    end
    CLI -->|"only access"| SK
    AG -.->|"no access"| FS
    AG -.->|"no access"| H
```

**Additional hardening** **(proposal)**:
- Never open a CDP port: the daemon launches Chromium with `--remote-debugging-pipe` and speaks CDP over that pipe.
- The Go daemon has no inspector and no environment variables that inject code at startup.
- Signed helper with hardened runtime. A keychain item with a user-presence ACL requires a binary signed with entitlements: it stays as a **(proposal)** under pending items.

### Other platforms and remote use **(proposal)**
- Windows: Windows Hello. Linux: polkit.
- Remote channel for headless machines or servers: a push to the phone or a host app that signs the approval with a key that is not in the agent's environment.

### `cooperative` mode
The daemon does not ask for authentication: it records the intent and executes. It is documented in the `--help` as **not secure**; it is for tests, not for preventing anything.

### How an irreversible step is detected
> The target rule is [page-model.md](page-model.md) section 7. The text below is what is implemented today; it still differs from that rule in the name list (this one has `checkout` and lacks `subscribe`, `donate` and others, and is not accent-insensitive), in links with an `href` inside a formless region, and in failing the step instead of asking for approval when a frame cannot be probed.

First the **element is resolved**, then it is classified. **Approvals apply only to payments.** A step is irreversible when:
- The agent marked it with `"irreversible": true`.
- It **submits a form or region that is about money**: a click on a button, link or other clickable element (editing a field, checkbox or select does not count), Enter inside it, or Space on a control in it, when that form or region holds a card field (`autocomplete` tokens `cc-number`, `cc-csc`, `cc-exp`, `cc-exp-month`, `cc-exp-year`, `cc-name`), a saved payment method (masked digits, "ending in 1234", "terminada en 1234") or an order total ("order total", "total a pagar", "total" next to a currency). The form is the control's own (ancestor or `form` attribute). Outside a form, the region is the nearest `dialog`, `section`, `fieldset`, `article`, `aside`, `main`, `header`, `nav`, `footer` or `body`, leaving out other forms that have their own submit. The probe reads the CDP DOM with `pierce: true` (closed shadow roots, frames of any size) and asks the session of every out-of-process frame in the region. If a frame cannot be inspected the step fails without running.
- The control's name (both the page index's and Chrome's accessible name, which includes CSS-generated content), or for Enter in a form field the name of the form's default submit button, contains, as whole words, one of (Spanish and English): `pay`, `buy`, `buy now`, `place order`, `complete purchase`, `checkout`, `pagar`, `comprar`, `finalizar compra`, `realizar pedido`, `confirmar compra`, `confirmar pago`. A name does **not** gate a plain navigation link: an `<a>` with an `http(s)` `href` that is not empty, `#...` or `javascript:`, without `role=button` or an inline `onclick`. Inside a payment form or region (previous point) that link is still gated.

Everything else runs without approval: POST forms, `delete`, `send`, `confirm`, `reservar` and similar names are **not gated** unless the agent flags them.

Request holding (next subsection) applies only to payment-provider origins, or to same-site non-GET requests inside a payment region.

### Detection by observed requests **(proposal, best effort)**
> **Superseded in part:** what triggers a hold is the payment rule of [page-model.md](page-model.md) section 7; how a hold proceeds (ledger, order, digest) is unchanged.

During a click on an element that is not classified as safe, the daemon **holds** non-GET `fetch`/XHR/form requests **to the same site and those directed to known payment providers**, until the step settles. `keepalive`/`sendBeacon` and a list of analytics domains are excluded. If it held any, the step becomes irreversible: approval -> intent in the ledger (with fsync) -> release of the requests.
- **When holding**: the daemon queries the ledger and takes the origin's `pending` reservation **at that moment**. An unresolved intent aborts the hold with `unknown_outcome`; a reservation from another session gives `busy`.
- **While waiting**: the held requests live in `awaiting_approval` until `--approval-timeout`. **The page may time out its own request** before the owner answers (documented limit: the step fails and it is reported).
- **Order**: the intent is written **AFTER** the approval, right before releasing the held requests. If the owner rejects or the deadline expires, the held requests are **aborted**, the origin reservation is released and **no intent is written** (status `denied` or `approval_timeout`). The page may be left half changed.
- **Digest**: the region of the clicked element, captured at the moment the request is held and **compared again before releasing** the requests.
- **GraphQL**: POSTs are inspected; an operation without `mutation` counts as a read and does not trigger the approval.
- **Limitation**: GET actions (`/confirm?token=`) are **not detected** with this method; only the name list covers them.
- Cost of false positives: actions such as "add to cart" also ask for approval.
- Future: a per-site list of safe actions to avoid this.

### What stays bound to the approval
- The approval is bound to a **digest** of a normalized allowed list, plus the step:
  - the target's identity (role + full name),
  - the names and values of the visible fields of the region (no hidden inputs or CSRF tokens),
  - the text that matches amount or currency patterns.
- **Region**: the form or, for buttons outside a form, the nearest `dialog` ancestor or landmark.
- **Volatile nodes** (those that mutated repeatedly in the last seconds: countdowns, tickers) are **excluded**.
- **Execution order**: the digest is computed **before** the dialog. After the approval: the daemon's own actionability check (scroll, visible, enabled, not covered; section 7), **digest recomputation**, and trusted dispatch on the same element. If the digest differs, it aborts with `digest_changed` (approval state machine). **A residual window of milliseconds remains** between the recomputation and the dispatch.
- **Dedupe**: it never silently skips a new purchase. It returns the previous result **only** on a retry of the **same** approval (same id) and **only if the `outcome` was `ok`** (T38); with `error`, `unknown` or `foreign_intent`, repeating the key gives `unknown_outcome` (7) until `intent resolve` (T46, T58). An identical new `act` needs a new approval and its dialog says "identical action N min ago".
- **Steps after the irreversible one are discarded**: the daemon reports it with the `steps_discarded` code in `notes` and they must be sent in a new `act`.

### Approval state machine (single source)
This subsection is the **only definition** of what happens to an approval: resumption, cancellation, retention, reservation and mutex. The other sections and [architecture.md](architecture.md) only summarize it and point here. If anything does not match the table, the table rules. Each row has an id (`T1`, `T2`, ...) and each row has a test (section 11).

An approval is identified by its **approval id** and its **idempotency key**. `intent resolve` and each job of `--jobs` have their own approval and follow the same table. `intent resolve` only differs in what it writes (T59 and T60, `intent resolve` rule below).

**States**
| State | Meaning |
|---|---|
| `evaluating` | The steps before the irreversible one are running. There is no dialog, reservation or approval record yet |
| `queued` | The approval needs a dialog, but another one is open and its own has not been shown yet. It already took the origin reservation; `--approval-timeout` **does not run**. There may or may not be a connected `act` |
| `waiting` | Dialog open and a connected `act` (or resumption) that is waiting |
| `open_detached` | Dialog open and no connected `act`: the last one returned `approval_pending` or disconnected. The session shows `awaiting_approval` |
| `approved_detached` | The owner approved and nobody is connected yet. The session shows `awaiting_approval` |
| `executing` | Dispatch in progress, **with or without a connected CLI**, of a granted approval: it re-queries the ledger, recomputes the digest, writes the intent and dispatches. A key or `--resume` in this state gives `busy` (9) with the id (T28), never 7 |
| `completed` | The dispatch finished and the result (`ok`, `error` or `unknown`) is in the ledger. A consumed approval that found a foreign intent is also `completed`: result `unknown` with reason `foreign_intent`, with no `intent` of its own |
| `rejected` | The owner rejected |
| `expired` | `--approval-timeout` expired with no answer, or the granted approval was not resumed in time (reason `grant_expired`, T24) |
| `cancelled` | The session was closed, Chromium or the daemon crashed, or the CLI disconnected in `executing`, always **before** writing the `intent`. An approval with an `intent` and no `done` is never `cancelled` |
| `digest_changed` | The digest differs after the approval |
| `not_actionable` | After the approval the element is not actionable |
| `unavailable` | Authentication is not available: the helper died, the screen locked, or reading the ledger or the `fsync` of the `intent` failed |
| `forgotten` | The retention expired, or the `dedupe_window` of a `completed` with `outcome: ok` expired, or a `completed` without `ok` was resolved with `intent resolve` (T58): the key becomes unknown again. If it belonged to a job, any move to `forgotten` (T42 or T58) closes the job's context |

`queued`, `waiting`, `open_detached` and `approved_detached` are the **open** states. **Consumed** = not reusable. The approval becomes consumed when the `intent` is written (T30) or when it ends in T26, T27, T48 or T49 (in `intent resolve`, when the resolution is written, T60). T51 does not consume. "Intent" is the `intent` entry of the ledger and carries the approval id and the key. "Before the intent" and "after the intent" are measured against its write with `fsync`.

**State and event table**
| Id | State | Event | Next state | `status` (exit) | OS dialog | Origin reservation | Intent in the ledger |
|---|---|---|---|---|---|---|---|
| T1 | none or `forgotten` | new `act` with an unknown or forgotten key (or no key), with the session free (T25, T29 and T47 take precedence) | `evaluating` | the `act` continues | none | none | none |
| T2 | none or `forgotten` | `--resume <id>` with an unknown or forgotten id | no change | `approval_not_found` (12), no note | none | none | none |
| T3 | `evaluating` | irreversible step with a free origin, no unresolved intent, helper available and no other dialog open (check order: see the rules) | `waiting` | the CLI waits `--approval-wait` | opens | `pending` is taken | none |
| T4 | `evaluating` | irreversible step with an unresolved intent on the origin (in `intent resolve` the targeted intent does not count) | no approval | `unknown_outcome` (7) | does not open | not taken | unchanged |
| T5 | `evaluating` | irreversible step with a reservation from another session | no approval | `busy` (9) | does not open | the other one stays | unchanged |
| T6 | `evaluating` | unreadable ledger or key, no interactive session, locked screen, no helper or `--no-input` | no approval | `approval_unavailable` (10) | does not open | not taken | none |
| T7 | `evaluating` | CLI disconnection or agent timeout | no approval | `interrupted` (130 or 143) if the client can print it | does not open | not taken | none (the daemon aborts at the next step boundary and never starts an irreversible step) |
| T8 | `evaluating` | `session close`, Chromium or daemon crash | no approval | `session_error` (5) or `daemon_error` (6) | none | none | none (there is no approval to cancel) |
| T9 | `waiting` | `--approval-wait` passes | `open_detached` | `approval_pending` (11) with the id | stays open | stays `pending`, the origin mutex is released | none |
| T10 | `waiting` | CLI disconnection or agent timeout | `open_detached` | `interrupted` (130 or 143) if it can print it | stays open | stays `pending`, the origin mutex is released | none |
| T11 | `waiting` | approve | `executing` | the `act` continues | closes | stays `pending` | none yet (see T30) |
| T12 | `waiting` | reject | `rejected` | `denied` (3) | closes | released | not written |
| T13 | `waiting` | `--approval-timeout` expires | `expired` | `approval_timeout` (3) | closes and invalidates the LocalAuthentication context | released | not written |
| T14 | `waiting` and `queued` with a connected CLI | same key or `--resume` from another client | no change | `busy` (9) with the id | no change | no change | no change |
| T15 | `waiting` and `queued` | `session close` or Chromium crash | `cancelled` | the connected `act`, if any, receives `session_error` (5) | closes and invalidates the context (in `queued` there is no dialog) | released | not written |
| T16 | `waiting` and `queued` | daemon crash | `cancelled` (persisted) | the connected CLI, if any, receives `daemon_error` (6). A retry of the same key gives `approval_not_found` (12) with `use_new_key` (or `unknown_outcome` (7) if an `intent` existed, T53) | closes with the process | discarded on startup | there is no `intent` in these states: on startup, the `pending` entry becomes the `cancelled` marker with the key, written to the ledger |
| T17 | `open_detached` | same key or `--resume` | `waiting` | the `act` continues: waits `--approval-wait` and, if it passes, T9 | stays open | stays `pending`, the origin mutex is taken again | none |
| T18 | `open_detached` | approve | `approved_detached` | none (nobody connected) | closes | stays `pending` | none |
| T19 | `open_detached` | reject | `rejected` | none (nobody connected) | closes | released | not written |
| T20 | `open_detached` | `--approval-timeout` expires | `expired` | none (nobody connected) | closes and invalidates the context | released | not written |
| T21 | `open_detached` and `approved_detached` | `session close` or Chromium crash | `cancelled` | none (nobody connected) | closes and invalidates the context | released | not written |
| T22 | `open_detached` and `approved_detached` | daemon crash | `cancelled` (persisted) | none (nobody connected) | closes with the process | discarded on startup | there is no `intent` in these states (it is only written in `executing`): on startup, the `pending` entry becomes the `cancelled` marker with the key, written to the ledger |
| T23 | `approved_detached` | same key or `--resume` | `executing` | the `act` continues | already closed | stays `pending`, the origin mutex is taken again | none yet (see T30) |
| T24 | `approved_detached` | the deadline of the granted approval expires without a resumption: max(dialog opening + `--approval-timeout`, approval moment + `approval_result_retention`) | `expired` with reason `grant_expired` | none (nobody connected) | already closed | released | no `intent` is written; the retained marker carries the reason `grant_expired` |
| T25 | `queued`, `waiting`, `open_detached` and `approved_detached` | new `act` (another key) on the session | no change | `busy` (9) with the id | no change | no change | no change |
| T26 | `executing` | ledger re-query: there is a foreign unresolved intent (the approval's own `pending` reservation does not count; in `intent resolve` the targeted intent does not count either). Checked after the ledger is readable (T49) and **before** actionability (T48) and the digest (T27) | `completed` | `unknown_outcome` (7), reason `foreign_intent` | already closed | released | no `intent` or `done` is written: the approval is consumed and the `unknown` result with reason `foreign_intent` is retained as a marker in the ledger, with the id of the foreign intent. A repetition of the key gives 7 again (T46), not 12. The marker is deleted when that foreign intent is resolved with `intent resolve` (T58) |
| T27 | `executing` | different digest (checked after T26 and T48); does not apply in `intent resolve` (T60) | `digest_changed` | `failed` (1), reason `digest_changed`, note `use_new_key` | already closed | released | not written, and the approval is consumed |
| T28 | `executing` | resumption (same key or `--resume`) while still `executing`, with or without a connected CLI (for example, after T34) | no change | `busy` (9) with the id | no change | no change | no change |
| T29 | `executing` | new `act` (another key) on the session, with or without a connected CLI | no change | `busy` (9) with the id | no change | no change | no change |
| T30 | `executing` | re-query with no foreign intent, actionable element and same digest | `executing` until the result | the `act` continues | already closed | stays `pending` until `done` | `intent` with `fsync` in the ledger, then in the log; the approval is consumed; then it is dispatched |
| T31 | `executing` | dispatch result `ok` | `completed` | `ok` (0) | already closed | released | `done` with `outcome: ok` |
| T32 | `executing` | dispatch result `error` | `completed` | `failed` (1) | already closed | released | `done` with `outcome: error` (counts as unresolved) |
| T33 | `executing` | dispatch result `unknown` | `completed` | `unknown_outcome` (7) | already closed | released | `done` with `outcome: unknown` (counts as unresolved) |
| T34 | `executing` | CLI disconnection or agent timeout **after the intent** | `executing` until the result | none: the final result is retained. A resumption in the meantime gives `busy` (9) with the id (T28) | already closed | stays `pending` until `done` | the `act` is not aborted after the intent: normal `done` |
| T35 | `executing` | `session close` **after the intent** | `executing` until `done` **(proposal)** | the close waits for `done` and then closes the session | already closed | released with `done` | normal `done` |
| T36 | `executing` | Chromium or daemon crash before the intent | `cancelled` (persisted if the daemon crashes) | `session_error` (5) or `daemon_error` (6) | already closed | released or discarded on startup | no `intent` is written: if the daemon crashed, on startup the `pending` entry without `intent` becomes the `cancelled` marker |
| T37 | `executing` | Chromium or daemon crash after the intent | `completed` (Chromium) / `none, see T53` (daemon) | `unknown_outcome` (7) | already closed | released (Chromium) or discarded on startup (daemon) | Chromium: `done` with `outcome: unknown`. Daemon: the `intent` stays without `done` (unresolved) and the `cancelled` marker is **not** created; the key or `--resume` gives 7 (T53) |
| T38 | `completed` | same key or `--resume` within `dedupe_window`, with `outcome: ok` | no change | the retained final result, with the same `status` and exit | none | no change | no change: it is never executed again |
| T39 | `rejected` or `expired` | same key or `--resume` within `approval_result_retention` | no change | `denied` or `approval_timeout` (3), note `use_new_key`. If the `expired` comes from T24 (the owner approved but the resumption arrived late), `approval_timeout` (3) with reason `grant_expired`, not "did not respond" | none | no change | no change |
| T40 | `cancelled` (always without `intent`) | same key or `--resume` within `approval_result_retention` | no change | `approval_not_found` (12), note `use_new_key` | none | no change | no change. If the approval has an `intent` without `done`, T53 wins |
| T41 | `digest_changed`, `not_actionable` or `unavailable` | same key or `--resume` within `approval_result_retention` | no change | the same original result: `failed` (1) with reason `digest_changed` or `not_actionable`, or `approval_unavailable` (10); note `use_new_key` in all three | none | no change | no change |
| T42 | `completed` with `outcome: ok` | `dedupe_window` expires (only `ok`: a `completed` with `error`, `unknown` or `foreign_intent` does not expire by window, see T46 and T58) | `forgotten` | none | none | no change | the ledger record stays (30 days) |
| T43 | `rejected`, `expired`, `cancelled`, `digest_changed`, `not_actionable` or `unavailable` | `approval_result_retention` expires | `forgotten` | none | none | no change | the key's marker is deleted |
| T44 | `forgotten` | same key | `evaluating` (it is T1) | the `act` continues | none | none | none |
| T45 | `forgotten` | `--resume <id>` | no change (it is T2) | `approval_not_found` (12), no note | none | none | none |
| T46 | `completed` | same key or `--resume` within `dedupe_window`, with `outcome: error` or `unknown` (includes `foreign_intent`, T26), **at any time**: the window does not forget it | no change | `unknown_outcome` (7) until `intent resolve` (T58): it never deduplicates | none | no change | no change: the `done` (or the `foreign_intent` result) counts as unresolved. After `intent resolve` it becomes `forgotten` (T58): the key no longer deduplicates and a new `act` asks for a new approval |
| T47 | `evaluating` | new `act`, or the same key, while the first `act` is still in `evaluating` | no change | `busy` (9) | none | no change | no change |
| T48 | `executing` | after the approval, the element is not actionable (covered, disabled or out of view; section 7). Checked after T26 and before the digest (T27); does not apply in `intent resolve` (T60) | `not_actionable` | `failed` (1), reason `not_actionable`, note `use_new_key` | already closed | released | no `intent` is written; the approval is consumed |
| T49 | `executing` | the ledger cannot be read on the re-query, or the `fsync` of the `intent` fails | `unavailable` | `approval_unavailable` (10); the first one already carries `use_new_key` | already closed | released | nothing is dispatched and the `intent` is not considered written; the approval is consumed |
| T50 | `queued`, `waiting` and `open_detached` | the authentication helper dies, the screen locks with the dialog open, or the dialog cannot be opened when the turn of a `queued` approval comes | `unavailable` | `approval_unavailable` (10) to the connected CLI, if any (`queued` and `waiting`); the first one already carries `use_new_key`; in `open_detached`, none (nobody connected) | closes if it was open | released | not written |
| T51 | `executing` | CLI disconnection or agent timeout **before the intent** | `cancelled` | none (the CLI is gone) | already closed | released | no `intent` is written and the approval is not consumed: an irreversible step is never started after a disconnection (section 2). A resumption gives `approval_not_found` (12) with `use_new_key` (T40) |
| T52 | `executing` | `session close` **before the intent** **(proposal)** | `cancelled` | the connected CLI, if any, receives `session_error` (5) | already closed | released | no `intent` is written; the session closes without waiting |
| T53 | none (the approval had an `intent` without `done` when the daemon crashed) | same key or `--resume <id>` of that approval, after restarting | no change | `unknown_outcome` (7), never `approval_not_found` (12) | none | no change: the `pending` reservation was discarded | the `intent` stays unresolved until `intent resolve` |
| T54 | `evaluating` | irreversible step with a free origin, no unresolved intent and helper available, but another dialog is open | `queued` | the CLI waits `--approval-wait` | not opened yet | `pending` is taken | none |
| T55 | `queued` | `--approval-wait` passes or the CLI disconnects | `queued` | `approval_pending` (11) with the id, or `interrupted` (130 or 143) if it can print it | not opened yet | stays `pending`, the origin mutex is released | none |
| T56 | `queued` with no connected CLI | same key or `--resume` | `queued` | the `act` continues: waits `--approval-wait` and, if it passes, T55 | not opened yet | stays `pending`, the origin mutex is taken again | none |
| T57 | `queued` | its turn comes (the previous dialog closed) | `waiting` if there is a connected CLI, `open_detached` if not | the `act` continues, or none if there is no CLI | opens; only now does `--approval-timeout` run | stays `pending` | none |
| T58 | `completed` with `outcome: error` or `unknown`, or with `foreign_intent`; or none with an `intent` without `done` (T53) | `intent resolve` finishes (T60) on its `intent` or, for `foreign_intent`, on the foreign intent that caused it | `forgotten` | none | none | no change | the resolution (`done` or `not_done`) is already in the ledger and the marker is deleted. After that, the key runs as a new `act` (T44) and `--resume <id>` gives `approval_not_found` (12, T45) |
| T59 | `evaluating` (`intent resolve` approval) | `intent resolve <id>` on an unresolved intent (checked first T62, then T63, then T4), with a free origin, no other unresolved intents (the targeted one does not count), helper available. **Ignores `pending` reservations from other sessions** (no `busy`, T5 does not apply) | `waiting`, or `queued` if another dialog is open (like T3 and T54) | the CLI waits `--approval-wait` | opens (or not yet, if `queued`) | `pending` is taken | none. Rejection and expiry: T12 and T13 (3); no authentication: T6 and T50 (10); another unresolved intent: T4 (7) |
| T60 | `executing` (`intent resolve` approval) | re-query with no foreign intent (the targeted one does not count) and readable ledger | `completed` | `ok` (0) | already closed | released | instead of the `intent` and the dispatch (T30) it writes the resolution (`done` or `not_done`) to the ledger with `fsync`, after the approval; no step is dispatched. The approval is consumed. If the ledger cannot be read or the `fsync` fails: T49 |
| T61 | `evaluating` | the `act` ends without reaching an irreversible step | no approval (there never was one) | the `act`'s own result (`ok`, `failed`, `ambiguous`, `partial`, etc.) | none | none | none. The key is not retained. The session is free: T47 stops applying |
| T62 | `evaluating` (`intent resolve` approval) | `intent resolve <id>` with an unknown or already resolved intent id | no approval | `invalid_input` (2), reason `intent_not_found` or `already_resolved` | does not open | not taken | none |
| T63 | `queued`, `waiting`, `open_detached`, `approved_detached` and `executing` (`intent resolve` approval) | another `intent resolve` on the same intent while that resolve is still open or `executing` | no change | `busy` (9) with the id of the open approval | no change (a second dialog is not opened) | no change | no change |
| T64 | `completed` (`intent resolve` approval, after T60) | `--resume <approval id>` within `dedupe_window` | no change | the retained result, `ok` (0), same as T38 | none | no change | no change: it is never written again. When `dedupe_window` expires it becomes `forgotten` (T42) |
| T65 | `executing` (`intent resolve` approval) | CLI disconnection or agent timeout, measured against the write of the resolution | **before** writing it: `cancelled`; **after**: `completed` | before: none, and a resumption gives `approval_not_found` (12) with `use_new_key`; after: none, the result is retained (T64) | already closed | released | before: nothing is written; after: the resolution is already written and it completes |

The events "approve", "reject" and "`--approval-timeout` expires" do not apply in `queued` (the dialog has not been shown yet), nor in `approved_detached` (the dialog is already closed), nor in `executing`. Held requests (detection by observed requests) follow the fate of the reservation: they are aborted on rejection, expiry, cancellation or `digest_changed`, and are lost if Chromium or the daemon crashes.

**Rules the table encodes**
- **Cancellation with a retained key**: a **cancelled approval without an `intent`** (session close, Chromium or daemon crash, or CLI disconnection before the intent) keeps its key **retained** with reason `cancelled` for `approval_result_retention`. The same key or `--resume` gives `approval_not_found` (12) with the `use_new_key` note (T40). After the retention the key is forgotten and runs as a new `act` (T43 and T44). After a daemon crash the in-memory record is lost: on startup, a `pending` entry **without an `intent`** becomes the `cancelled` marker with its key (T16, T22, T36). A `pending` entry whose approval **does have an `intent` without `done`** does not become a marker: it is an unresolved intent and its key or `--resume` gives `unknown_outcome` (7), never 12 (T37, T53).
- **Lookup of a key or `--resume`** (complete and ordered list; the first matching step applies): 0) known key with a different steps hash: `invalid_input` (2), which wins over everything else; 1) key in `evaluating`: `busy` (9) (T47); 2) approval in an open state (`queued`, `waiting`, `open_detached`, `approved_detached`): T14, T17, T23 or T56 apply depending on the state and whether a CLI is connected; 3) approval in `executing` (with or without a connected CLI, even if it already has an `intent` without `done`): `busy` (9) with the id (T28), not 7; 4) unresolved intent bound to that key or id (the `intent` carries them) or `completed` with `error`, `unknown` or `foreign_intent` (does not expire by window, until T58): `unknown_outcome` (7); 5) `cancelled` marker: `approval_not_found` (12) with `use_new_key`; 6) retained result (`ok`, `rejected`, `expired`, `digest_changed`, `not_actionable`, `unavailable`; T38, T39, T41); 7) if there is nothing, an unknown key runs as a new `act` and an unknown id gives `approval_not_found` (12) without a note.
- **Check order for a new irreversible step** (`evaluating`): 1) readable ledger, otherwise `approval_unavailable` (10, T6); 2) unresolved intent on the origin (`unknown_outcome`, T4); 3) reservation from another session (`busy`, T5); 4) helper and screen available and no `--no-input` (otherwise `approval_unavailable`, T6, **without taking the reservation**); 5) only then is the reservation taken and the state moves to `waiting` (T3) or `queued` (T54). In `executing`: 1) readable ledger (T49); 2) foreign intent (T26); 3) actionable element (T48); 4) digest (T27); 5) `fsync` of the `intent` (T49) and dispatch (T30).
- **`intent resolve`**: targets **one** unresolved intent. T4 and T26 exclude that intent (the others do count). Instead of writing an `intent` and dispatching (T30), it writes the resolution (`done` or `not_done`) to the ledger after the approval and returns 0 (T60). Its approval is identified by the id of the targeted intent (it carries no idempotency key; the `approval_requested` event brings the `approval_id` and the intent id). An unknown or already resolved id gives `invalid_input` (2) (T62); another resolve of the same intent while one is open or `executing` gives `busy` (9) with the id of the open approval, without a second dialog (T63). After T60, `--resume <approval id>` returns the retained result within `dedupe_window` and then becomes `forgotten` (T64). A disconnection in `executing` is measured against the write of the resolution: before it, it cancels and writes nothing; after it, it completes and is retained (T65). Its approval goes through `queued`, `waiting`, `open_detached` and `approved_detached` like any other (T59): rejection and expiry give 3, no authentication gives 10.
- **Queued approvals**: a `queued` approval already holds the origin reservation, has no dialog and its `--approval-timeout` does not run. With `--approval-wait` it gives `approval_pending` (11) (T55); `session close` moves it to `cancelled` (T15); when its turn comes (arrival order) it moves to `waiting` or `open_detached` and its deadline starts running (T57).
- **Serial resumptions by approval id**: while there is a connected `act` or resumption in `queued` or `waiting` (T14), and in `executing` **with or without a connected CLI** (T28), a resumption returns `busy` (9) with the approval id. Once `completed` with `outcome: ok`, repetitions return the retained final result (dedupe) and **never execute again** (T38); with `error`, `unknown` or `foreign_intent` they give `unknown_outcome` (7) (T46) until `intent resolve` (T58).
- **Different digest or non-actionable element after the approval**: `failed` (exit 1) with reason `digest_changed` (T27) or `not_actionable` (T48), without an intent, with the reservation released, the approval consumed and the `use_new_key` note. If the ledger cannot be read or the `fsync` of the `intent` fails: `approval_unavailable` (10), no dispatch, reservation released and approval consumed (T49).
- **Own reservation on re-query**: when a resumption queries the ledger again, it excludes the `pending` reservation of **its own approval** (same approval id): a resumption never blocks itself (T26, T30).
- **Paused session TTL** **(proposal)**: the inactivity TTL does not run in `queued`, `waiting`, `open_detached` or `approved_detached` and is counted again when the session leaves those states.
- **Retention deadlines**: `approval_result_retention` (default 10 min) governs `rejected`, `expired`, `cancelled`, `digest_changed`, `not_actionable` and `unavailable`. `dedupe_window` (default 10 min) governs `completed` with `outcome: ok` (T42); a `completed` with `error`, `unknown` or `foreign_intent` does not expire by window, only with `intent resolve` (T58). Retention markers and retained results are written to the ledger on every state change (with their expiry time), not only in memory: they survive a restart and the idle exit. A granted approval that is not resumed lives until max(dialog opening + `--approval-timeout`, approval moment + `approval_result_retention`) (T24).
- **Unknown key or id**: a key the daemon never saw, or that was already forgotten, runs as a new `act` with a new dialog if needed. `approval_not_found` only applies to an unknown or forgotten `--resume <id>` (T2, T45) and to a `cancelled` approval without an `intent` within the retention (T40).

```mermaid
stateDiagram-v2
    [*] --> evaluating: T1 new act with unknown key
    forgotten --> evaluating: T44 same key
    evaluating --> waiting: T3 and T59 irreversible or intent resolve with free origin
    evaluating --> queued: T54 and T59 another dialog is open
    queued --> waiting: T57 its turn comes with a connected CLI
    queued --> open_detached: T57 its turn comes without a CLI
    queued --> cancelled: T15 and T16 session close or crash
    queued --> unavailable: T50 helper or screen
    waiting --> unavailable: T50 helper dies or screen locks
    open_detached --> unavailable: T50 helper dies or screen locks
    waiting --> open_detached: T9 and T10 approval-wait passes or the CLI disconnects
    open_detached --> waiting: T17 same key or resume
    waiting --> executing: T11 approve
    open_detached --> approved_detached: T18 approve
    approved_detached --> executing: T23 same key or resume
    waiting --> rejected: T12 reject
    open_detached --> rejected: T19 reject
    waiting --> expired: T13 approval-timeout expires
    open_detached --> expired: T20 approval-timeout expires
    approved_detached --> expired: T24 no resumption in time
    waiting --> cancelled: T15 and T16 session close or crash
    open_detached --> cancelled: T21 and T22 session close or crash
    approved_detached --> cancelled: T21 and T22 session close or crash
    executing --> cancelled: T36 T51 T52 and T65 crash, disconnection or close before the intent
    executing --> digest_changed: T27 different digest
    executing --> not_actionable: T48 element not actionable
    executing --> unavailable: T49 unreadable ledger or fsync fails
    executing --> completed: T26 T31 to T33 T37 T60 and T65 foreign intent, dispatch result or resolution
    completed --> forgotten: T42 dedupe_window expires with outcome ok
    completed --> forgotten: T58 intent resolve on a non-ok result
    not_actionable --> forgotten: T43 retention expires
    unavailable --> forgotten: T43 retention expires
    rejected --> forgotten: T43 retention expires
    expired --> forgotten: T43 retention expires
    cancelled --> forgotten: T43 retention expires
    digest_changed --> forgotten: T43 retention expires
```
The diagram shows only the transitions that change state. The rows with no state change (T2, T4 to T8, T14, T25, T28 to T30, T34, T35, T38 to T41, T45 to T47, T53, T55, T56, T61 and T62 to T64) and the T37 note (daemon, no state) are only in the table.

## 6. `act` execution
```mermaid
sequenceDiagram
    participant C as CLI
    participant D as Daemon
    participant P as Script in the page
    participant I as intents.jsonl
    participant L as log.jsonl

    C->>D: act(session, steps, idempotency-key) or act --resume id
    D->>D: first resolve whether it is a resumption: --resume id or a known idempotency key
    D->>D: if it is a resumption, resolve it per the approval state machine without re-executing the previous steps
    D->>D: if it is not a resumption (includes an unknown or forgotten key), take the session mutex or return busy with the id if an approval is open
    D->>D: find the session or recover from the checkpoint
    loop for each step
        alt navigation step (goto)
            D->>D: validate the destination scheme
            D->>P: navigate over CDP (rod), the local proxy validates every request (SSRF)
            D->>D: wait for load and a quiet DOM with a per-step cap
            D->>P: build indexes (1 pass, O(N))
        else click, type, select, press, scroll
            D->>P: resolve the target (id to handle and box)
            P-->>D: element or ambiguous or failed
            alt irreversible step
                D->>D: take the origin mutex
                D->>I: query the ledger: if it cannot be read, approval_unavailable without taking the reservation
                D->>I: unresolved intent on the origin gives unknown_outcome
                D->>D: pending reservation from another session gives busy
                D->>D: helper, screen and --no-input: if authentication is not possible, approval_unavailable without taking the reservation
                D->>I: record the pending reservation of the origin
                D->>D: compute the digest and generate the idempotency key if missing
                D->>D: ask the OS for owner authentication (if another dialog is open the approval stays queued, the CLI waits approval-wait and the dialog lasts approval-timeout from when it is shown)
                D-->>C: early event line with the approval id
                alt approved
                    D->>I: re-query the ledger: if it cannot be read, approval_unavailable without dispatching
                    D->>D: foreign intent gives unknown_outcome with foreign_intent
                    D->>D: own actionability check: if not actionable, failed with not_actionable without intent
                    D->>D: recompute the digest: if it differs, failed with digest_changed without intent
                    D->>I: append intent and fsync (F_FULLFSYNC), and if it fails, approval_unavailable without dispatching
                    D->>L: append intent
                    D->>D: approval consumed (definition in section 5)
                    D->>D: dispatch real input over CDP
                    D->>D: wait for quiet network and DOM with a per-step cap
                    D->>I: append done with outcome ok, error or unknown
                    D->>L: append done
                    D->>D: release the reservation and the origin mutex
                else still open or queued after approval-wait
                    D->>D: release the origin mutex, the pending reservation stays taken
                    D-->>C: approval_pending with id and the session moves to awaiting_approval
                else rejection, expired deadline, helper down or screen locked with the dialog already open
                    D->>I: release the pending reservation, without intent
                    D-->>C: denied, approval_timeout or approval_unavailable
                end
            else repeatable step
                D->>D: dispatch real input over CDP
                D->>D: wait for quiet network and DOM with a per-step cap
            end
        end
        D->>D: detect navigation, dialogs and popups by events
    end
    D->>P: diff (accumulated mutations) or outline if it navigated
    P-->>D: final state
    D-->>C: JSON
```
- **Write-ahead**: a **per-origin mutex** is held during the irreversible stretch (except on `approval_pending`, see below): query the ledger -> compute the digest -> approval -> recompute the digest -> append `intent` to `intents.jsonl` **first**, with `fsync` (`F_FULLFSYNC` on macOS) -> then to `log.jsonl` -> dispatch -> `done` -> release the mutex. If the approval stays `approval_pending`, the `act` ends and the **origin mutex is released**: only the **origin's `pending` reservation** persists (it blocks other sessions with `busy`; it does not count as an unresolved intent). On resumption the **mutex is taken again**. The resumption is resolved before running steps and never re-executes the previous ones. All the behavior of resumption, cancellation and retention: see the approval state machine (section 5). The approval is consumed according to the definition in section 5 (approval state machine): when the `intent` is written (T30) or when it ends in T26, T27, T48 or T49 (**at most once**); T51 does not consume. The `done` and `intent` records are only written for irreversible steps.
- **Idempotency**: default deduplication applies **only to `act`s that contain an irreversible step**; if the agent did not pass `--idempotency-key`, the daemon **generates one and returns it**. The final result is indexed by **idempotency key + steps hash** (the approval digest is only a check, it is never needed to find a retry) and is valid for a **short window**: the `dedupe_window` config key (default 10 min), separate from `approval_result_retention`. Reusing an idempotency key with **different steps** returns `invalid_input` (exit 2). It **never silently skips a new purchase**: it returns the previous result only on a retry of the **same** approval (same id); an identical new `act` needs a new approval and the OS dialog mentions "identical action N min ago". An intent resolved with `--not-done`, or whose `outcome` is not `ok`, **never deduplicates**: repeating the key after a `done` with `error` or `unknown` (or after a `foreign_intent`) gives `unknown_outcome` (7) until `intent resolve` (T46): `dedupe_window` only forgets `ok` results (T42). After `intent resolve` the approval becomes `forgotten` (T58), the key runs as a new `act` and `--resume <id>` gives `approval_not_found` (12). Dedupe applies **only** to `act`s with an irreversible step (T38); an `act` without an irreversible step is not deduplicated, even if `--idempotency-key` is passed, and T61 retains nothing (the key is not stored). The `done` record stores a **summary of the result**, so a deduplicated call returns it; if there is no `done`, it returns `unknown_outcome`.
- **Budget**: each `act` has a total cap of steps (`--timeout`, default 30 s, below the typical bash timeout of an agent). If it runs out, the `act` ends between steps and reports it. The approval wait has its own deadlines (`--approval-wait` and `--approval-timeout`) and does not count against this cap.

## 7. Implementation and complexity
### General rule
- **N** = DOM nodes. **M** = interactive elements (M much smaller than N). **C** = nodes changed since the last read. **K** = text chunks. **F** = frames (iframes). **R** = name references (`aria-labelledby`, `label for`).
- **One O(N) pass per document**, when it loads. After that, the cost is proportional to what changed, with the exceptions listed in the table.
- **One daemon -> page round trip per step to resolve the target**, not one per element. The real input is dispatched by the daemon over CDP.
- Cost that cannot be avoided: **after mutations, every style read forces a browser style/layout recalculation**. It is one per step, not one per node.

### How a step is executed
The isolated-world script **only resolves the target**: it returns an **object reference**, and the daemon gets the `backendNodeId` with `DOM.describeNode`. The daemon does the rest over CDP, with its own logic:
- **Scroll into view and measure**: `DOM.scrollIntoViewIfNeeded` and `DOM.getBoxModel`.
- **Own actionability check**: visible, enabled and not covered (`DOM.getNodeForLocation` at the click point must return the target or a descendant). It goes **before** the final digest of section 5.
- **Dispatch**: `Input.dispatchMouseEvent`, `Input.insertText` and `Input.dispatchKeyEvent`. They are trusted events (`isTrusted`), not synthetic ones (except `input` and `change` of the native `select`, see below).
  - **`type`**: first it focuses the element (`DOM.focus`). By default it **replaces** the current value (selects all and then `Input.insertText`); with `"append": true` it appends. For masked inputs or inputs that react to keys, the step option `"keys": true` sends one `Input.dispatchKeyEvent` per character.
  - **`select` on a native `<select>`**: it sets the value from the isolated world and fires `input` and `change`. Those events are **untrusted** (`isTrusted` false). Keyboard alternative: focus, arrows and Enter. If its `change` triggers a navigation or a submit, the step is classified by effect like any other (section 5).
  - **`select` on a custom dropdown** (custom listbox): handled with clicks, like any element.
- **Actionability is our own**: there is no library auto-wait. We implement this logic ourselves on top of CDP (see the language decision in section 10).
- **Navigation, dialogs and popups are detected with daemon-side events**, not with the result of `evaluate`.

**Dialogs**

> **Superseded:** accepting a `confirm`, `beforeunload` or `prompt` needs approval only when the step that raised the dialog was a payment ([page-model.md](page-model.md) section 7); otherwise it is repeatable.

| Type | Policy |
|---|---|
| `alert` | It is accepted; `notes` carries `dialog_accepted` and the text goes under `page` |
| `confirm`, `beforeunload` | The `act` stops with `dialog_pending` and the text goes under `page`; the agent answers with the `dialog` step. **Accepting them is irreversible by default** and goes through the approval of section 5 |
| `prompt` | The `act` stops with `dialog_pending`; the agent answers with `{"dialog": {"accept": "text"}}` or `dismiss`. Accepting with text is **irreversible by default if the effect is not known** and goes through the approval of section 5; dismissing is repeatable |

A pending dialog **blocks the page**: in the meantime `read` returns the last cached state with the `dialog_pending` note.

**Pages**: the daemon keeps a list of pages with one **active**. A new tab or popup (including 3DS and OAuth) becomes the active one and is reported with the `new_tab` code in `notes` (the title goes under `page`). The `switch` step changes tab.

### State inside the page
The script is injected with CDP `Page.addScriptToEvaluateOnNewDocument` with `worldName` (isolated world), through a rod CDP session. That way it exists from the moment each document starts and the MutationObserver sees all changes.

```mermaid
flowchart TB
    subgraph Page["Injected script (per document)"]
        REG["Registry: WeakMap node -> id"]
        NODES["Table by id: role, name, state, visible, interactive, hash"]
        IDX["Index: (role, normalized full name) -> ids"]
        NIDX["Secondary index: name only -> ids"]
        INTR["List of interactive elements (M)"]
        CHUNKS["Text chunks with heading path (K)"]
        INV["BM25 inverted index (lazy)"]
        LOG["Mutation log since the last read"]
    end
    MO["MutationObserver + input and change events"] --> LOG
    LOG -->|"incremental update"| NODES
    NODES --> IDX
    NODES --> NIDX
    NODES --> INTR
```

### The single pass
A single DFS with two phases:
- **Pre-order**: visibility check and pruning.
- **Post-order**: aggregation (text, hash, chunks).

**Where it runs**: the index, the hash, the digest and the diff are computed in a **CDP isolated world** (injected with `Page.addScriptToEvaluateOnNewDocument` and `worldName`). The page cannot read or replace the isolated world's state, but it shares the DOM. In the **main world** only minimal hooks remain: the `addEventListener` wrapper and the capture of `attachShadow`. Their data reaches the daemon through a **binding** and is treated as **untrusted hints**. It is not assumed that a closure protects the natives from the page.

1. **Visibility**: `checkVisibility({visibilityProperty: true, opacityProperty: true})` plus a size and clipping check. `contentVisibilityAuto: true` is **not** used for actionability: those sections are rendered when scrolling.
   - `display:none` prunes the subtree.
   - **`visibility:hidden` does not prune**: the children may be visible.
   - **`aria-hidden` does not prune for actionability** (it only affects the accessible name).
   - **Collapsed** content (closed `<details>`, accordions, inactive tabs) is indexed for `search` with a `collapsed` mark.
   - Invisible text (off-screen, transparent, zero size) **does not enter the chunks**.
2. **Role**: by tag or by `role`. O(1) per node.
3. **Name**, in two phases:
   - **In the pass**, content-based names are computed (`aria-label`, `alt`, `title`, `placeholder`, text). A node's text is built from the already computed text of its children; if each node read its full `textContent`, the cost would be O(N x depth).
   - **In a second O(R) pass**, references are resolved (`aria-labelledby`, `label for`), with **dependency edges**: if a referenced node changes, its dependents are updated.
   - The index key uses the **normalized full name**. Trimming (80 characters) is **for display only**.
4. **Interactive**: interactive role, `tabindex`, `onclick`, `cursor:pointer` **only if it differs from the parent** (otherwise every descendant of a clickable element would inherit it), or a registered click listener. A minimal hook in the main world **wraps `EventTarget.prototype.addEventListener`** to register click-type listeners, **as best effort** and as an untrusted hint: React or Vue delegate events at the root. For ambiguous candidates, `DOMDebugger.getEventListeners` is queried on demand over CDP. Nested candidates are deduplicated.
5. **Subtree hash** (Merkle): includes **role, hash of the full name, state** (`disabled`, `checked`, `value`, `expanded`, `selected`) **and hash of the text**, plus the children's hashes. It is combined with an **order-independent combiner**: sum of the children's hashes modulo 2^64. When a child is inserted, removed or changed, its old contribution is subtracted and the new one added, so each ancestor update is O(1) and the total is O(C x depth). A mere reordering of children does not change the hash (the diff takes it from the mutation log).
6. **Chunks**: visible text accumulates under the last heading seen. After the initial pass the chunks are **rebuilt lazily**, only when `search` or `extract` is requested.
7. **Indexes**: `(role, normalized full name) -> ids`, a secondary name-only index (so `{"click":"Friday 13"}` is O(1)) and the list of interactive elements.

Styles are read without writing anything to the DOM during the pass, so the browser computes the layout **only once** in the pass and not on every read.

### What the MutationObserver watches (and what it does not)
- Attributes with `attributeFilter` (only the relevant ones), to avoid floods.
- It also listens to the **`input`** and **`change`** events.
- When computing the diff it **reads the properties** (`value`, `checked`, `selected`, `expanded`) of the interactive elements: O(M).
- A `class` or `style` change on an ancestor **does not re-walk the subtree**: visibility is marked dirty and only the visibility of the **interactive descendants** is rechecked. Text chunks are not touched until `search` or `extract` is requested.
- CSS-only changes (`:hover`, `:checked ~`, media queries, transitions) do not generate mutations: they are detected by **rechecking the visibility of the M interactive elements when computing the diff**.
- **Shadow roots**: the main-world hook captures `attachShadow` and notifies through the binding (untrusted hint). **Closed** shadow roots are read through the CDP DOM with `pierce: true`, which reads them **regardless of when they were created** **(verify in tests)**, not through JavaScript references.
- `takeRecords()` is called before every read, so no pending records are lost. That call **does not advance the diff base**: the records are kept in a buffer until the end of the `act`, so a `read` step does not reset the diff.
- **Documented limits**: closed shadow roots created before the startup script cannot be **observed** with the MutationObserver (reading through CDP does work) and the content of `canvas` can be neither observed nor read.
- **v1 limits**: elements inside closed shadow roots can be **read but not acted on**. Cross-origin iframes (OOPIF) are dispatched through their **own CDP session**, with the frame's coordinate offset.

### Complexity per operation
| Operation | Cost | How |
|---|---|---|
| Build indexes on load | O(N) + O(R) | Single DFS and a second reference pass |
| Find element by role + name | **O(1)** | Hashmap with the full name |
| Find element by name only | **O(1)** | Secondary index by name |
| Fuzzy search if there is no exact match | O(M) | Trigrams over interactive elements. **It never acts**: it returns `ambiguous` with the options |
| `outline` | O(L) | L = landmarks + headings + forms, already registered |
| `actions` | O(M) | Already built list; viewport filter |
| Diff after an action | O(C + M) in scripting | MutationObserver log plus a read of the interactive elements' properties; no tree comparison. **Exception**: the browser's style/layout recalculation scales with the page; it is browser cost, not our script's |
| Update indexes after changes | O(C x depth) | Incremental hash per ancestor O(1). With a `class` or `style` change on an ancestor: dirty visibility and a recheck of only the descendant interactive elements, without re-walking the subtree |
| Did the page change? (for cache) | O(1) | Compare the root hash |
| Index for `search` | O(T) | T = words of the text. Chunks and the index are marked dirty when there are changes and are rebuilt lazily on the next `search` or `extract` |
| `search` query | O(occurrences + K log k) | Inverted index + top-k with a heap. BM25 specification below |
| `extract` | O(S + F_c x query) | S = already published structured data. One BM25 query per schema field. **No LLM**; it costs no tokens |
| `images` | O(I) | I = visible images, metadata only |
| `look` | O(1) plus capture | Capture of a crop, scaled down; the CLI writes it in the agent's environment and returns the path |
| `network` | O(R_n) | R_n = stored JSON responses (bounded buffer: last 50, truncated bodies); URL filter. Output cap of 20 |
| Element query by text/role | O(matches log k) | Top-k with a heap |
| Checkpoint per step | O(1) amortized | Append to the log; cookies/storage only if there is a change mark |
| iframes | O(F) round trips | One per cross-origin frame; each with its own script |

### `extract` without an LLM
`extract(schema)` is **deterministic** and uses no model. It returns:
- **(a) Structured data that the page already publishes**: JSON-LD and schema.org, microdata, tables and form values.
- **(b) For each schema field, the 1 or 2 best BM25 fragments** as candidates.

Each field's query is built from the **field name plus optional `hint` words** from the schema, for example `"cancellation": {"hint": "cancel void refund"}`.

The **agent's own LLM** composes the final JSON. That way the tool is deterministic and does not depend on any provider.

### BM25 specification
- **IDF** = ln(1 + (K - n + 0.5) / (n + 0.5)), always positive on small corpora (n = chunks that contain the term).
- **Parameters**: k1 = 1.2, b = 0.75.
- **Tokens**: lowercase, accent-stripped and light stemming (es/en).
- **Output**: a 500-character window centered on the best matching passage.
- **Score floor**: below 0.2 x the best score, or below an absolute minimum, the result is `no_match`.

Future, **not v1**: an optional user-configured endpoint, and MCP sampling (the server asks the client's LLM to read the candidates).

### When everything is rebuilt (O(N))
- Navigation to a new document.
- More than half of the nodes changed (a route change in an SPA): it is cheaper to rebuild than to apply the changes one by one.

### Waiting without sleeping
After each step it waits for **events**: no pending network requests and no mutations for 300 ms. Never a fixed `sleep`. For the wait to end:
- The quiet window **ignores long-lived connections** (WebSocket, SSE, beacons, repeated polling) and **subtrees that always mutate** (carousels, tickers).
- **Per-step cap** (for example, 5 s) and **total budget per `act`** (`--timeout`, default 30 s).
- When the per-step cap is reached, the step continues and `notes: ["page_not_settled"]` is reported.
- If the next step names a target, **waiting for that specific condition is preferred** (the element appearing) over the general quiet.

## 8. Sessions and checkpoints
```
$XDG_CONFIG_HOME/tokk/   # default ~/.config/tokk, 0700
  config.json              # config only (changes made by the human on the host): confirmation mode, allow-private, `approval_timeout_min`, `approval_timeout_max`, `step_timeout_max`, security allowlists, NAT64 switch, memory budget, TCP listener (off by default), approval_result_retention, dedupe_window, daemon_idle_ttl
  token                    # only with TCP enabled: created by `tokk daemon install` (0600), rotated by `tokk daemon rotate-token` and mounted into the container as a secret

$XDG_STATE_HOME/tokk/    # default ~/.local/state/tokk, 0700
  intents.jsonl            # intent ledger, outside the TTL sweep (encrypted, proposal)
  sessions/
    s_123/
      storage.json         # cookies + localStorage + sessionStorage (encrypted, proposal)
      log.jsonl            # intent / done per irreversible step and allowed-list repeatable steps (encrypted, proposal)
      meta.json            # created, last use, current url
  jobs/
    j_9/                   # context of a job: its log goes here. If the job keeps its context, the directory moves to sessions/<s_id>/ (section 9)

Runtime (socket, created by launchd or the installer; section 2)
  /Users/Shared/tokk/run/   # 0750, group tokk (separate user case)
    tokkd.sock              # 0660
  $TMPDIR/tokk-<uid>/       # single-user case on macOS, 0700, socket 0600 ($XDG_RUNTIME_DIR/tokk on Linux); the plist uses the already resolved absolute path
  127.0.0.1:<port>          # only with TCP enabled: second named socket of the plist, fd 4 (the Unix socket is fd 3)
```
With launchd there is no `daemon.lock` and no `daemon.pid`: launchd guarantees the single instance. Until then, the auto-start files `daemon.pid`, `daemon.lock` and `daemon.log` live next to the socket (Daemon lifecycle, section 2). The `look` PNGs are not stored in the state: the CLI writes them in the agent's environment (section 3).
- Permissions `0600` on files and `0700` on directories: they contain logged-in sessions.
- `log.jsonl` is append-only: writing a step is O(1). It **redacts by default**: it only stores the field types from the allowed list (date, number of guests, search text, selects); the rest is not stored and sensitive ones (section 3) stay as the field name and `"redacted"`. Recovery reports what was not stored as lost.
- The contexts of `--jobs` log under `$XDG_STATE_HOME/tokk/jobs/<id>/`. A job **keeps its context only in `queued`, `waiting`, `open_detached`, `approved_detached`, `executing` or `completed`; any other final state closes it** (also if the job is promoted to an `s_` session). A `completed` job closes its context when it moves to `forgotten` (T42 or T58). A job that keeps it becomes an implicit session and its directory moves to `sessions/<s_id>/` with an `s_` id (section 9), so that recovery and `session close` find it.
- **sessionStorage** is captured with startup-script hooks. **IndexedDB** is optional.
- `storage.json` is rewritten only if a **dirty flag** says so; the storage is not re-serialized to compare it.
- `storage.json`, `log.jsonl` and `intents.jsonl` are encrypted with the same system keychain key **(proposal)**.
- Session inactivity TTL (default 30 min). The TTL is paused while the approval is open and counted again when it leaves that state **(proposal)**; what `session close` does with an open approval: approval state machine (section 5). **When the TTL expires the checkpoint is deleted**: recovery only works within the TTL. `session close` also deletes the directory. The TTL closes the session's context (checkpoint and directory), but never touches the ledger: an unresolved intent, including a `completed` job with a non-`ok` result, still gives `unknown_outcome` (7) with its key until `intent resolve`.

### Intent record (write-ahead)
For an irreversible step, with the **origin mutex** held during the stretch (`approval_pending` releases it and the resumption takes it again), the order is:
1. Query the ledger (readable, no unresolved intent, no reservation from another session) and check that there is a helper and a screen, record the origin's `pending` reservation, compute the digest, ask for the approval (`queued` if another dialog is open), re-query the ledger, check that the element is actionable and recompute the digest. If the approval stays pending, the mutex is released, the reservation stays taken and the session moves to `awaiting_approval` (section 5); if it is rejected or expires, the reservation is released without writing `intent`.
2. Append `{"intent": ...}` to `intents.jsonl` **first**, with `fsync` (`F_FULLFSYNC` on macOS), and then to `log.jsonl`.
3. The approval becomes **consumed** (at most once), per the definition of the approval state machine (section 5): it happens when the `intent` is written (T30).
4. Dispatch the step.
5. Append `{"done": ...}` with `outcome` `ok`, `error` or `unknown`. **Every exit after an `intent` writes `done`.**

A `done` with `outcome: unknown`, or an `error` that happened after dispatch, **counts as unresolved**. If the daemon crashes between the two writes of the `intent`, the ledger rules: `intents.jsonl` has the intent even if `log.jsonl` does not.

`act`s with an irreversible step are deduplicated by idempotency key + steps hash (the approval digest is only a check), in a short window; the others are not deduplicated even with an explicit `--idempotency-key` (T61 retains nothing; section 6).

### Intent ledger
`$XDG_STATE_HOME/tokk/intents.jsonl` stores every `intent` and its `done`, **outside the session TTL sweep**: it survives `session close` and expiry.
- If the ledger cannot be read, irreversible steps return `approval_unavailable` (fail closed, section 2).
- While an unresolved intent exists for an origin, **any irreversible step on that origin, in any session**, returns `unknown_outcome` (exit 7).
- The **`pending` reservation** of an origin (approval in progress) is not an unresolved intent: it blocks other sessions with `busy`. It carries the approval id and the key (the `intent` carries them too). When the daemon starts, each `pending` entry stops reserving the origin and is resolved as follows: if its approval **has no `intent`** (nothing was dispatched), it becomes a `cancelled` marker with that key, which is kept for `approval_result_retention` and then deleted; if it **has an `intent` without `done`**, it does not become a marker: the `intent` is an unresolved intent and the key or `--resume` gives `unknown_outcome` (7), never `approval_not_found`. The lookup order of a key is in section 5 (lookup of a key or `--resume`). When it is released in the other cases: the same state machine.
- **Retention markers** and the retained results of `completed` live in this ledger with their expiry time, not only in memory. Which deadline governs each one and when they are deleted: retention rules in section 5. The `intent` and `done` entries are kept for 30 days.
- `tokk intent list` shows the unresolved intents.
- `tokk intent resolve <id> --done` records that the step was executed. `--not-done` records that it was not and **authorizes a retry**. Its approval is identified by the intent id (without an idempotency key): an unknown or already resolved id gives `invalid_input` (T62), another open resolve of the same intent gives `busy` (T63), and after T60 `--resume <approval id>` returns the retained result (T64). They target **one** unresolved intent: that one does not block its own approval, and on approval they write the resolution instead of an `intent` (T59 and T60). **Both require** the OS authentication of section 5; the dialog says "there is an unresolved previous attempt" when one exists. They use the **same approval contract as `act`** (`--approval-wait`, `approval_pending`, `--resume`) and the same approval state machine (section 5).
- **Retention**: resolved entries are kept for 30 days. Unresolved ones do not expire.

### Recovery
Recovery is **lazy**: it happens on the next `act` on the session, not when the daemon starts.

```mermaid
flowchart TD
    C["act --session s_123"] --> V{"Session alive in the daemon?"}
    V -->|Yes| RUN["Execute"]
    V -->|No| F{"Is there a checkpoint within the TTL?"}
    F -->|No| E["exit 5: session does not exist"]
    F -->|Yes| N["New context with storage.json, go to the last URL"]
    N --> L{"Is there an unresolved intent (without done, or done with unknown or error after dispatch)?"}
    L -->|No| RP["Repeat non-sensitive type and select, on the same page"]
    RP --> OK["change: recovered, with the sensitive parts to fill in again; continue"]
    L -->|Yes| UO["status unknown_outcome, exit 7"]
    UO --> VER["Verify: confirmation email, my bookings"]
    VER --> ASK["Ask the user, then tokk intent resolve"]
```
- Recovery goes to the **last URL**. It repeats only the repeatable form steps (`type`, `select`) with **non-sensitive** values stored by the log, **only on the same page**. Sensitive fields are reported as lost so they can be filled in again. It returns `change: recovered` and the `recovered` note.
- **POST or single-use URLs are not revisited**: they are reported. **Single-use URL** **(proposal)**: one that carries token-like parameters in the query, or any navigation that followed an irreversible step.
- An unresolved intent (without `done`, or `done` with `unknown` or `error` after dispatch) produces `unknown_outcome` (exit 7), not `recovered`. First **verify** (confirmation email, "my bookings") and then **ask the user**; the result is recorded with `tokk intent resolve`. It is not retried automatically.

## 9. Parallelism: `--jobs`
```json
{"jobs": [
  {"url": "https://a.com/reservations", "steps": [{"read": {"extract": "@schema.json"}}]},
  {"url": "https://b.com/reservations", "steps": [{"read": {"extract": "@schema.json"}}]},
  {"from_session": "s_123", "steps": [{"read": "actions"}]}
]}
```
- The `extract` spec goes inline or as `@file`; **the CLI resolves the `@file`, never the daemon**.
- Each job in its own context of the same Chromium.
- `"from_session": "s_123"` starts the job with the login of an existing session.
- Bounded concurrency (default 4) to avoid saturating memory.
- A failing job does not stop the others; the output is an array with the state of each job.
- The jobs' contexts **count against the session and context cap** (section 2).
- A job with an irreversible step follows the same rules as any session: it asks for the owner's authentication (the job waits), writes `intent` and `done`. Its approval follows the approval state machine (section 5). If the approval is still open after `--approval-wait`, the job stays `approval_pending` with its id and is resumed **by id only** with `--resume <id>`. The results array carries each job's `approval_id` and `--resume` takes **one id at a time**.
- **Job context**: a job **keeps its context only in `queued`, `waiting`, `open_detached`, `approved_detached`, `executing` or `completed`; any other final state closes it** (`rejected`, `expired`, `cancelled`, `digest_changed`, `not_actionable`, `unavailable`, and also if the job is promoted to an `s_` session). A `completed` job closes its context when it moves to `forgotten` (T42 or T58). A job that keeps its context becomes an **implicit session**: it receives its own `s_` id, checkpoint and TTL, and its directory moves from `jobs/<id>/` to `sessions/<s_id>/` so that recovery and `session close <s_id>` find it (the promotion when the irreversible step has already executed is a **(proposal)**). It counts against the session and context cap until it is closed. Each job has its **own idempotency key** and its **own early event line** `approval_requested` (with that job's `approval_id` and `idempotency_key`). Repeating the whole `--jobs` request runs a **new request**: jobs are resumed only by id with `--resume <id>`. Each job's `--approval-timeout` runs from when **its dialog is shown** (dialogs are serial). The session TTL closes the job's context (checkpoint and directory) but never touches the ledger: a `completed` job with a non-`ok` result still gives `unknown_outcome` (7) with its key until `intent resolve`.
- **Aggregate exit code**, with precedence **7 > 3 > 10 > 12 > 11 > 1 > 8 > 0**: 7 if any job ended in `unknown_outcome`; otherwise 3 if any was `denied` or `approval_timeout`; otherwise 10 if any ended in `approval_unavailable`; otherwise 12 if any ended in `approval_not_found`; otherwise 11 if any ended in `approval_pending`; otherwise 1 if **all** jobs failed; 8 (`partial`) if **some** failed; 0 if all succeeded. Codes outside the precedence list (2 `invalid_input`, 4 `ambiguous`, 5 `session_error`, 6 `daemon_error`, 9 `busy`) count as a **job failure**. The per-job state goes in the array (the agent reads `status` first).
- Each job logs under `$XDG_STATE_HOME/tokk/jobs/<id>/` (section 8).
- The jobs' contexts are closed when they finish, unless the job is in `queued`, `waiting`, `open_detached`, `approved_detached`, `executing` or `completed` (any other final state closes its own).
- Each job's `network` buffer is bounded like in a session (last 50 responses, truncated bodies).

## 10. Repository structure
One language and one binary:
- **`tokk` client and daemon in Go**: a single static `tokk` binary with the `tokk daemon run` subcommand. The client runs on every step, so its startup is always paid for and Go handles it well. The daemon uses **go-rod** to speak CDP. Go cross-compiles easily for macOS, Linux and Windows.
- **Injected script in JavaScript**: it stays JS, because it runs in the page. It is embedded in the binary with `go:embed`.

**Decision (project owner)**: the daemon is Go + rod, not Node + Playwright. Reasons: one language and toolchain; one static binary for client and daemon (`tokk daemon run` subcommand, no second binary); less controller memory (0.8% of the total with Go against 3.6% with Node, and Chromium dominates in both cases, see "Memory"); and the design already implements its own actionability over CDP, so Playwright's auto-wait is not needed. Cost: there are no Playwright locators, auto-wait or tracing. Actionability, frame and OOPIF handling and CDP input dispatch are implemented by us (already specified in section 7).

### Client benchmark (decision)
Startup + Unix socket round trip against a Node daemon that answers ~1.5 KB. Apple M5, `hyperfine -N`, 300 runs after 20 warm-up runs.

| Client | Mean | Min | Max | Binary | Max memory |
|---|---|---|---|---|---|
| Go | 5.4 ± 2.4 ms | 3.8 ms | 11.8 ms | 2.1 MB | 4.9 MB |
| Rust | 4.9 ± 3.0 ms | 2.9 ms | 13.0 ms | 303 KB | 1.5 MB |
| Node | 73.9 ± 6.1 ms | 59.7 ms | 98.9 ms | n/a | ~39 MB |

Go and Rust tie within the noise; Node is about 14 times slower. **Go** is chosen for simplicity and cross-compilation. Rust would only win on size and memory, which are irrelevant for this client.

```
tokk/
  cmd/tokk/       # single binary: client and `daemon` subcommand (run, install, uninstall, status, rotate-token)
  internal/
    client/       # argument parsing, validation against the schema, socket, JSON output, exit codes, intent (no daemon startup)
    daemon/
      server/     # socket and peer uid, launchd check-in by name (launch_activate_socket), egress proxy with credential
      session/    # session manager, TTL, checkpoints
      approval/   # approvals, per-origin reservations, held requests
      ledger/     # intents.jsonl, write-ahead log, idempotency keys
    cdp/
      actionability/  # visible, enabled, not covered, stable
      input/      # real input dispatch through Input.*
      frames/     # iframes, OOPIF and per-frame CDP sessions
    page/
      script/     # *.js embedded with go:embed: single pass, indexes, observer, diff, BM25
    extract/      # structured data (JSON-LD, microdata, tables, forms) and BM25 candidates
  native/macos/   # Swift helper for LocalAuthentication (proposal)
  schema/         # JSON schema of steps, modes and output: single source for the client, the daemon and the --help
  test/
    fixtures/     # local HTML pages: standard, div-onclick, SPA, iframes (including a cross-origin one), modal, shadow DOM, dialogs, masked input, native `<select>`, custom listbox
    perf/         # pages of 1k, 10k and 50k nodes to measure the pass and the diff
  README.md
```
- **The schema is the single source**: it validates the CLI input, generates the `--help` and, in v2, the MCP `tools/list`.
- **Tests on local pages**: no depending on real sites for tests to pass.
- **Performance tests**: they check that the pass scales linearly (10k nodes is about 10 times 1k) and that the diff is **O(C + M), not O(C)** in scripting time. **Style/layout recalculation** is the exception: it scales with the page and is browser cost. That is why the test measures **scripting separately from style/layout** (performance trace) and asserts a **bounded slope**, not constant time: with growing N and fixed C and M, scripting barely grows. A CSS-only change (`:hover`, `:checked ~`) is detected by rechecking the M interactive elements.

## Memory
Benchmark on Apple M5, with the same Chromium (`chromium-1248`, headless), a fixture page of 6,307 nodes and the median of 3 RSS samples.

| Stack | Controller N=0 / 1 / 5 | Chromium N=0 / 1 / 5 | Total N=5 | `evaluate` mean / p95 |
|---|---|---|---|---|
| Node + Playwright | 116 / 71 / 77 MB | 430 / 829 / 2,048 MB | ~2.1 GB | 0.56 / 1.03 ms |
| Go + rod | 12 / 14 / 14 MB | 338 / 673 / 1,693 MB | ~1.7 GB | 0.25 / 0.36 ms |

**Conclusions**
- The controller is 3.6% (Node) or 0.8% (Go) of the total. **Chromium dominates**: about 330 MB per context with this page.
- The difference in Chromium between the two stacks probably comes from the **launch flags** (the binary is the same). It is under investigation.
- **Memory budget**: the session and context cap is also bounded by memory (config, for example 4 GB by default: about 10 contexts at ~330 MB each) **(proposal)**.
- **Levers**: cap on live contexts; quickly close idle contexts while keeping `storageState` on disk and reopen them on demand; block images, fonts and media by default; Chromium launch flags.
- **Daemon language for v1**: Go + rod (decision made, see section 10). It also weighs that actionability and CDP dispatch (section 7) are our own logic.

## 11. Risks to cover with tests
| Risk | Test that covers it |
|---|---|
| Daemon startup by launchd | N simultaneous clients against the launchd-activated socket: a single daemon remains and all connect; if it dies, `KeepAlive` restarts it and the client returns `daemon_error` (6) without touching locks or sockets |
| launchd check-in by name | The daemon gets the sockets from launchd by name (Unix and TCP). A daemon crash (kill -9) is restarted by launchd; a clean exit on idle (exit 0) or by SIGTERM is not restarted (`SuccessfulExit: false`) |
| Cold start with `KeepAlive` and `Sockets` | Verify on macOS whether `KeepAlive` with `Sockets` starts the daemon when the plist is loaded or on the first request on the socket **(verify)** |
| Idle exit | With a session, an approval in `queued`, `waiting`, `open_detached`, `approved_detached` or `executing`, or held requests, the daemon does not exit on idle; with none of that it exits after `daemon_idle_ttl`. The retention markers are already in the ledger: after exiting and starting again, the same key still gives the same result within the retention |
| Crash with an open approval, no intent | Kill the daemon with a dialog open (or `queued`, or `executing` before the intent): the dialog closes, the same key or `--resume` gives `approval_not_found` (12) with `use_new_key` (the key persists as `cancelled`), and the `pending` reservation is discarded on startup (T16, T22, T36, T40) |
| Daemon crash after the intent | Kill the daemon with an `intent` written and no `done`: on startup, the same key or `--resume` gives `unknown_outcome` (7), never `approval_not_found` (12); the `cancelled` marker is not created and the `intent` stays unresolved until `intent resolve` (T37, T53) |
| Chromium crash or recycling with an open approval | Kill Chromium with an open approval: the OS dialog closes (the test asserts it), the approval moves to `cancelled`, the reservation is released and the held requests are lost; recycling by time or pages is deferred while an approval is open (T15, T21) |
| Resumption without re-executing steps | An `act` with previous steps and an irreversible one, repeated with the same key or `--resume`: the previous steps are not re-executed and the daemon continues at the pending step; an unknown `--resume <id>` gives `approval_not_found` (12) and an unknown key runs as a new `act` (T1, T2, T17, T23) |
| Retention of the approval result | After `denied` or `approval_timeout`, a resumption within `approval_result_retention` returns the same result (exit 3, `use_new_key`); after the window the key is forgotten and runs as a new `act` and `--resume <id>` gives `approval_not_found` (12); `dedupe_window` is configured separately (T39, T43 to T45) |
| Two concurrent `--resume` | With an `act` already connected to the approval (`waiting` or `executing`), a second resumption returns `busy` (9) with the approval id; once `completed`, repetitions return the retained result and do not execute the step again (T14, T28, T38) |
| Cancelled key | After `session close`, Chromium or daemon crash (always before the intent), the same key or `--resume` gives `approval_not_found` (12) with `use_new_key` during `approval_result_retention`; after the retention the key is forgotten and runs as a new `act` (T40, T43, T44) |
| `digest_changed` after the approval | Change the region between the dialog and the dispatch: `failed` (1) with reason `digest_changed` and note `use_new_key`, no `intent` in the ledger, reservation released and approval consumed (T27, T41) |
| Own reservation excluded on resumption | On resumption, the ledger re-query does not count the `pending` reservation of the same approval and the resumption does not block itself; a foreign unresolved intent does give `unknown_outcome` (T26, T30) |
| TTL paused during the approval | With an approval in `queued`, `waiting`, `open_detached` or `approved_detached`, the session does not expire by TTL even if more than the TTL passes; when it leaves those states the TTL is counted again **(proposal)** |
| Promotion of a job to a session | A job in `queued`, `waiting`, `open_detached`, `approved_detached`, `executing` or `completed` receives an `s_` id, its directory moves from `jobs/<id>/` to `sessions/<s_id>/` and `session close <s_id>` and recovery find it; a job in any other final state (`rejected`, `expired`, `cancelled`, `digest_changed`, `not_actionable`, `unavailable`) closes its context, also if it was already promoted to `s_`; a `completed` job closes its context when it moves to `forgotten` (T42 or T58) |
| The state table is covered | A table-driven test walks **every row** of the approval state machine (T1 to T65) and asserts next state, `status` and exit, dialog, reservation and intent |
| Dedupe vs non-`ok` results | After a `done` with `outcome: error` or `unknown` (and after `foreign_intent`), repeating the key or `--resume` within `dedupe_window` gives `unknown_outcome` (7) and executes nothing; with `ok` it returns the retained result; after `intent resolve` the key no longer deduplicates (T38, T46, T58) |
| Forgetting `completed`: `ok` vs non-`ok` | With `outcome: ok`, after `dedupe_window` the approval moves to `forgotten` and the key runs as a new `act` (T42, T44). With `error`, `unknown` or `foreign_intent`, after the window the same key or `--resume` still gives `unknown_outcome` (7) (T46). `intent resolve` on that intent takes the approval to `forgotten`: the key runs as a new `act` and `--resume <id>` gives `approval_not_found` (12) (T58, T44, T45). With `foreign_intent`, the marker is deleted when the foreign intent is resolved (T26, T58) |
| Resumption in `executing` with no connected CLI | Disconnect the CLI after the intent (T34) and repeat the key or `--resume` before `done`: `busy` (9) with the id, not 7 or 12 (T28); new `act` with another key: `busy` (T29). With the `done` already written, T38 or T46 apply. In `open_detached`, a helper failure has no CLI to notify (T50) |
| `intent resolve` with its own approval | With a single unresolved intent, `intent resolve <id>` is not blocked by T4 or T26, ignores the `pending` reservations of other sessions (no `busy`) and moves to `waiting` or `queued` (T59); with another unresolved intent on the origin it gives `unknown_outcome` (7) (T4). On approval it writes the resolution (`done` or `not_done`) to the ledger, writes no `intent` and dispatches nothing, and returns 0 (T60). Rejection and expiry give 3 (T12, T13); no authentication gives 10 (T6, T50); unreadable ledger or failed `fsync` gives 10 (T49) |
| Check order in `evaluating` | With an unreadable ledger and at the same time an unresolved intent and a foreign reservation: `approval_unavailable` (10) wins; without a broken ledger, `unknown_outcome` (7) wins over `busy` (9); with the helper down or the screen locked, `approval_unavailable` (10) **without taking the reservation** (nothing to release) (T3 to T6) |
| Repeated `act` or key during `evaluating` | A second `act` or the same key while the first is still in `evaluating` gives `busy` (9) (T47) |
| Check order in `executing` | With a foreign intent and a different digest at the same time, `unknown_outcome` (7) with reason `foreign_intent` wins; the approval is consumed and a repetition of the key gives 7 and not 12 (T26, T27, T46) |
| Element not actionable after the approval | Cover or disable the element after the dialog: `failed` (1), reason `not_actionable`, no `intent`, reservation released, approval consumed and note `use_new_key`; the same key gives the same within the retention (T48, T41) |
| Unreadable ledger or failed `fsync` in `executing` | With the ledger unreadable after the approval, or with an `fsync` of the `intent` that fails: `approval_unavailable` (10), no dispatch, reservation released and approval consumed (T49) |
| Helper dead or screen locked with the dialog open | Kill the helper or lock the screen with the approval `waiting`, `open_detached` or `queued` (when its turn comes): `approval_unavailable` (10), dialog closed and reservation released (T50) |
| Disconnection before and after the intent | Disconnect the CLI in `executing` before the intent: nothing is dispatched, the approval moves to `cancelled` and the resumption gives `approval_not_found` (12) (T51). After the intent: the `act` continues until `done` and the result is retained (T34). `session close` likewise: before the intent it cancels (T52), after it waits for `done` **(proposal)** (T35) |
| Queued approvals | With a dialog open, a second approval stays `queued` with its reservation taken and no dialog (T54); with `--approval-wait` it gives `approval_pending` (11) (T55); its `--approval-timeout` does not run while it waits; when the first dialog closes it moves to `waiting` (or `open_detached` without a CLI) and the deadline starts (T57); `session close` cancels it (T15); a resumption with no connected CLI waits again (T56) and with a connected CLI gives `busy` (T14) |
| Generated key and early event | An `act` without a key receives a generated one; killing the CLI right after the early event leaves the id available and `--resume` resumes it. The event is **a single JSON line on stderr** (`event: approval_requested`, with `approval_id` and `idempotency_key`), stdout carries a single JSON, and `interrupted` and `approval_pending` repeat both ids |
| Session with an open approval | A resumption is resolved before `busy`; a new `act` on the session gives `busy` (9) with the id; `read` serves the cache; from another session, an irreversible step on the same origin gives `busy` while the `pending` reservation exists (T5, T25) |
| Mutex vs reservation in `approval_pending` | With `approval_pending` the origin mutex is released and only the `pending` reservation remains; the resumption takes the mutex again (T9, T17) |
| `session close` with an open approval | The approval moves to `cancelled`, the dialog closes and the reservation is released (T15, T21); with the approval in `executing`, the close waits for `done` **(proposal)** (T35) |
| Approval with no `act` waiting | Approving with the CLI disconnected: `approved_detached`; a timely resumption uses it (T23); a late one receives `approval_timeout` (3) with reason `grant_expired` within `approval_result_retention` (T24, T39); an approval granted near the end of the window is kept for at least `approval_result_retention` |
| Late resumption of a granted approval (`grant_expired`) | The owner approves with the CLI disconnected and there is no resumption until the window expires: the approval moves to `expired` (T24); the next resumption gives exit 3 `approval_timeout` with reason `grant_expired`, not "did not respond" (T39) |
| `act` that ends without an irreversible step | An `act` in `evaluating` that ends without reaching an irreversible step creates no approval: it returns its own `status` (`ok`, `failed`, `ambiguous`, `partial`...), does not retain the key and leaves the session free; a following new `act` no longer gives `busy` (T61, T47) |
| Key lookup: order of steps 0 to 3 | 0: repeating a known key with a different steps hash gives `invalid_input` (2), even if that key also has an unresolved intent, a `cancelled` marker or a retained result. 1: repeating the key while the first `act` is still in `evaluating` gives `busy` (9) (T47). 2: an open approval applies T14, T17, T23 or T56. 3: an `executing` approval gives `busy` (9) (T28). Steps 4 to 7 follow |
| `intent resolve` with approval | `resolve --done` with the owner absent: `approval_pending` with id, `--resume` resumes it and the same state table applies; it emits the same `approval_requested` event line on stderr as `act` (with `approval_id` and the intent id, without an idempotency key) |
| `intent resolve`: lifecycle | `intent resolve` with an unknown or already resolved id: `invalid_input` (2), reason `intent_not_found` or `already_resolved`, no dialog (T62). Another resolve of the same intent while one is open or `executing`: `busy` (9) with the id of the open approval, no second dialog (T63). After T60 (exit 0), `--resume <approval id>` returns the retained result within `dedupe_window` and then `approval_not_found` (12) (T64, T42). Disconnection in `executing`: before writing the resolution, `cancelled` and nothing written; after, it completes and is retained (T65) |
| Dedupe only with an irreversible step | An `act` without an irreversible step repeated with an explicit `--idempotency-key` runs again and retains nothing (T61); only the `act` with an irreversible step deduplicates (T38) |
| TTL vs non-`ok` `completed` | With a `completed` job with `error` or `unknown`, the session TTL expiring closes its checkpoint and directory, but the key still gives `unknown_outcome` (7) until `intent resolve` |
| Recovery with a non-`ok` `done` | After recovery, an intent with a `done` `unknown` or `error` after dispatch gives `unknown_outcome` (7), not `recovered` |
| Bounded approval settings | `--approval-timeout` outside `[min, max]` is bounded to the configuration; `--timeout` and `TOKK_TIMEOUT` are bounded by `step_timeout_max`; mode, `allow-private`, `approval_timeout_min`, `approval_timeout_max`, `step_timeout_max`, allowlists, NAT64, memory budget, TCP listener, `approval_result_retention`, `dedupe_window` and `daemon_idle_ttl` are not accepted by flag or by variable |
| Memory budget | With the budget exhausted, a new session or context gives `session_error` with the reason |
| Retention of requests with the ledger | With an unresolved intent on the origin, the click with held requests aborts the hold with `unknown_outcome`; the digest is compared again before releasing |
| The agent cannot start or replace the daemon | From the isolated environment, `tokk daemon install` fails because of OS permissions (no client-side detection) and the client does not create or delete sockets, locks or pids |
| Socket peer uid | A uid outside the allowed list is rejected (`getpeereid` or `LOCAL_PEERCRED`) |
| Container reaches the daemon | From Docker Desktop and Colima, with `TOKK_ADDR=tcp://host:port` and `TOKK_TOKEN_FILE`, `host.docker.internal` reaches `127.0.0.1:<port>` with the bearer token and without a token it is rejected; the token by flag or as a variable value is rejected **(proposal, verify)**. The TCP listener is off by default; enabling it requires running `tokk daemon install` again (it rewrites the plist), which declares the second socket, and the daemon gets both by name; the token file is created with `0600` and `tokk daemon rotate-token` invalidates the previous one |
| Approval vs the agent tool's timeout | Approval open longer than `--approval-wait`: the CLI returns `approval_pending` (11) with the id and the dialog stays; repeating the `act` with the same key (or `--resume`) returns the final result; a CLI disconnection does not close the dialog; `--approval-timeout` expiring does |
| Read POST does not ask for approval | A search POST or a GraphQL one without `mutation`, a beacon and an analytics domain neither hold nor ask for approval; a payment POST on the same site does |
| Held request and rejection | If the owner rejects or the deadline expires, the held requests are aborted and there is no `intent` in the ledger |
| Fail closed | Without the encryption key or with an unreadable ledger, an irreversible step returns `approval_unavailable` (10) |
| Dedupe does not skip new purchases | An identical new `act` within the window asks for a new approval and the dialog says "identical action N min ago"; only the retry of the same approval returns the previous result |
| Step execution in the isolated world | A page that replaces `Function.prototype`, `Node.prototype` and `addEventListener` does not alter the index, hash or digest; closed shadow roots (created before or after the startup script) are read with CDP `pierce: true` **(verify)** |
| Own actionability and CDP dispatch | The object reference from the isolated world reaches the daemon and `DOM.describeNode` returns the `backendNodeId`; a covered element (`DOM.getNodeForLocation` returns another node), disabled or out of view does not receive the click; click and typing go out through `Input.*` with `isTrusted` |
| `type` and `select` on real inputs | Masked input: `type` focuses (`DOM.focus`) and inserts, and with `"keys": true` it sends one key per character and the mask ends up well formed. Native `<select>`: the value changes and `input` and `change` are fired (untrusted); if the page ignores them, the keyboard alternative selects it. Custom listbox: handled with clicks. `type` replaces the field's existing value and with `"append": true` it appends. A `<select>` whose `change` navigates or submits a form is classified by effect (it asks for approval if irreversible) |
| Click inside a cross-origin iframe (OOPIF) | The click is dispatched through the frame's CDP session with the coordinate offset and reaches the right element; an element inside a closed shadow root is read but not acted on |
| `data:` and blocked schemes | Navigation to `data:`, `blob:`, `filesystem:` and `ftp:` is blocked by the CDP navigation policy |
| Daemon crash between the two writes of the `intent` | Kill the process between `intents.jsonl` and `log.jsonl`: the next `act` returns `unknown_outcome` from the ledger |
| SSRF to loopback, IPv6 and rebinding | Fixtures with `127.0.0.1`, `[::1]`, `::ffff:127.0.0.1`, hosts in decimal and hex, 6to4, Teredo and a DNS that changes IP between resolutions; also `file:`, `data:`, `blob:`, `filesystem:`, `ftp:`, `chrome:` and a redirect to loopback; `64:ff9b::/96` blocked by default and configurable |
| Secrets repeated in the output (value scrubbing) | A page that repeats the typed value in text, URL, title and `network` body: no output contains it; a 16-digit Luhn sequence comes out masked; a value shorter than 6 characters is not scrubbed by value; an order or confirmation number that passes Luhn does not break legitimate output |
| CSS-only change | `:hover` and `:checked ~` show a button: the diff detects it without mutations |
| Delegated listeners in React or Vue | Fixtures with a single listener at the root: the element is detected as interactive (CDP `getEventListeners`) |
| `prompt` and `beforeunload` dialogs | The `act` stops with `dialog_pending`; accepting asks for approval; dismissing does not |
| The approval timeout closes the OS dialog | `--approval-timeout` expiring: the context is invalidated and the dialog disappears; without a graphical session it gives `approval_unavailable` (exit 10) |
| GraphQL mutation detection | A POST with `mutation` triggers the approval and one without `mutation` does not; a GET `/confirm?token=` is not detected (documented limitation) |
| Diff base across `read` steps | A `read` in the middle of an `act` does not reset the base: the final diff includes the changes prior to the `read` |
| Idempotency after a retry | The same `act` within the window returns the summary with `outcome: ok`; with an `outcome` other than `ok` it gives `unknown_outcome` (7) and with `--not-done` it does not deduplicate; reusing the key with different steps gives `invalid_input` (2); the result is found by key + steps hash without needing the approval digest |
| Agent isolation | From the agent's context, the state directory, the keychain and the helper are not readable; `tokk daemon install` cannot write to the human's `~/Library/LaunchAgents` |
| CLI conventions | stdout a single JSON (no ANSI); diagnostics and event lines (one JSON object per line with `event`) on stderr; `--format` default depends on TTY; `NO_COLOR`; `"v": 1` in every payload; SIGINT exits with 130 and SIGTERM with 143; `@@` escapes `@`; `--no-input` gives `approval_unavailable`; `TOKK_ADDR` and `TOKK_TOKEN_FILE` are respected; `approval_not_found` exits with 12 |
| `--jobs` aggregate | A job `ambiguous` (4), `session_error` (5), `daemon_error` (6) or `busy` (9) counts as a failure: all failed gives 1 and some gives 8; the array carries the `approval_id` of each pending job and `--resume` takes one id at a time; a job in `approval_pending` is an implicit session with an `s_` id (`session close <s_id>` closes it and frees the cap), repeating the whole `--jobs` runs a new request and the approval deadline runs from when its dialog is shown |

## 12. Open questions
- Exact list of words that mark a step as irreversible, and in which languages.
- Remote approval channel (push to the phone or a host app that signs) and Windows and Linux equivalents (section 5).
- How the native LocalAuthentication helper is packaged (signing, hardened runtime, keychain ACL) and what the dialog shows.
- How the agent is isolated in practice: a container with the socket mounted or a separate macOS user (section 5).
- Where the references to secrets live (system keychain) and how they are registered.
- Keychain item with a user-presence ACL: requires a binary signed with entitlements **(proposal)**.
- Scope of the irreversible-step heuristic: strict per-site allowlist **(proposal)**.
- Verify access from containers (`host.docker.internal` to the loopback TCP with a token).
- Verify the launchd check-in by name from Go (cgo or minimal shim) on macOS **(proposal)**.
- Default values for the minimum and maximum approval deadline and for the memory budget **(proposal)**.
- Chromium launch flags and a memory benchmark.
