# Base architecture: a browser for agents

Single architecture document. The detailed design of the CLI, including the approval state machine, is in [design.md](design.md). How a page is modeled and projected into token-budgeted views with refs shared by `read` and `act` is in [page-model.md](page-model.md). Items marked **(proposal)** have not been discussed yet.

## 1. Goal
Give an agent the ability to **look things up, interact and buy** on websites:
- with few round trips to the model,
- without filling the context,
- without losing the page between calls,
- without ever repeating an irreversible action,
- and with the same core exposed as MCP, CLI or API.

## 2. Principles
1. **Simplest first**: service API -> search API -> fetch to markdown -> browser.
2. **Two tools for the agent**: `act` (do) and `read` (read). `session`, `daemon` and `intent` are administration commands, not agent tools. `help` is a mode of `read`, not a separate tool.
3. **Several steps per call**: what is expensive is the round trips to the model, not the clicks.
4. **Read only what is needed**: outline, search and extraction instead of the full page.
5. **Every `act` returns the final state**: diff or outline.
6. **Stateful sessions and checkpoints**: the page survives between calls and crashes.
7. **Irreversible = approval with physical presence**: paying or confirming is never repeated on its own and is approved by the host owner with OS authentication (in v1 macOS: Touch ID or password). **Superseded in part:** approvals gate payments only ([page-model.md](page-model.md) section 7). It protects actions executed **through `tokk`** against an agent that is prompt-injected or makes mistakes; it does **not** protect against an agent with a shell as the same user. The approval covers **only the steps CLASSIFIED as irreversible**: the classification is heuristic and an action via GET or with a name outside the list can bypass it (a strict per-site allowlist is a **(proposal)**). That is why the agent runs **isolated** (container or separate user) with access only to the daemon socket, and the daemon is managed by the human on the host (launchd). The agent does not take part in the approval: it calls `act` and, if the owner does not answer within `--approval-wait` (20 s by default), it receives `approval_pending` with an id and resumes by repeating the `act` with the same key or with `--resume <id>`, without re-executing the previous steps. What happens in each case (resumption, rejection, expiry, cancellation, retention, `busy` and per-origin reservation): see the approval state machine in [design.md](design.md) section 5. Detection by observed requests (holding requests) is **best effort**: the page can time out its own request while waiting. Before executing, the intent is recorded (write-ahead, first in the ledger) and the approval is consumed only once. An unresolved intent blocks new irreversible steps on that origin until someone resolves it.
8. **The agent decides; the tool is deterministic and does not use an LLM**.

## 3. Overview
```mermaid
flowchart LR
    U["User"] --> C["Channel: app, WhatsApp, chat"]
    C --> A["Agent: loop with the main LLM"]
    A <--> L["Main LLM"]
    A --> I{"Interface"}
    I -->|MCP| M["MCP server"]
    I -->|CLI| K["tokk CLI"]
    I -->|HTTP| H["HTTP API"]
    M --> N["Core: act / read"]
    K --> N
    H --> N
    N --> S["Session manager"]
    N --> R["Page reader"]
    R --> SL["Deterministic extract: structured data + BM25 candidates"]
    S --> P["Chromium pool"]
    S <--> CK[("Checkpoints")]
    P --> W["Websites"]
    N --> V[("Secrets vault")]
    A <--> MEM[("User memory")]
```

### Components
| Component | Responsibility |
|---|---|
| **Agent** | Loop: sends messages and tools to the LLM, runs the tools, returns results. It does not see secrets or take part in the approval (the service resolves the secrets and the OS asks for the approval) |
| **Interface** | Thin adapter: translates MCP, CLI or HTTP into calls to the core. It has no logic |
| **Core** | Implements `act` and `read`. All the logic lives here |
| **Session manager** | Creates, reuses, expires and recovers sessions. Writes checkpoints |
| **Page reader** | Outline, actions, BM25 search, extraction without an LLM (structured data and candidates), diff. Page model and views: [page-model.md](page-model.md) |
| **Chromium pool** | Warm Chromium processes; one browser context per session |
| **Checkpoints** | Per session: cookies, localStorage, sessionStorage, URL and step log (with intent and result) |
| **Vault** | Credentials and payment tokens. The LLM only sees references |
| **Memory** | User preferences and data |

## 4. One core, several interfaces
The logic is written **once** in the core. MCP, CLI and HTTP are input and output translations.

```mermaid
flowchart TB
    subgraph Interfaces
        M["MCP: tools/list, tools/call"]
        K["CLI: tokk act, tokk read"]
        H["HTTP: POST /act, POST /read"]
    end
    subgraph Core["Core"]
        ACT["act(session, steps, jobs)"]
        READ["read(session, mode)"]
    end
    M --> ACT
    M --> READ
    K --> ACT
    K --> READ
    H --> ACT
    H --> READ
```

| Interface | When to use it |
|---|---|
| **MCP** | The agent is an MCP client (most agent frameworks). Typed tools, no code |
| **CLI** | The agent has a terminal tool (`bash`), or for scripts and manual tests. Returns JSON on stdout |
| **HTTP** | Another service wants to use it directly, with no agent in between |

## 5. Tool contract
### `act`
```json
{
  "session": "s_123",
  "steps": [
    {"goto": "https://trattoria.com/reservations"},
    {"click": "Accept cookies"},
    {"select": ["Guests", "4"]},
    {"click": "Friday 13"},
    {"read": "actions"}
  ]
}
```
- `session`: optional. If missing, a new session is created and its id is returned.
- `steps`: steps in order. Types: `goto`, `click`, `type`, `select`, `press`, `scroll`, `switch`, `dialog`, `wait`, `read`.
- `type` replaces the current value of the field (selects all and then inserts the text) unless it carries `"append": true`. A `select` whose `change` triggers a navigation or a submit is classified by effect, like any step.
- `jobs`: an alternative to `steps` to run several tasks in parallel (section 7.4).
- ~~Steps point by visible **role + name**, not by ref.~~ **Superseded:** steps accept refs (`@12`) as well as role + name, and add `upload`, `hover` and `back` ([page-model.md](page-model.md) sections 3.3 and 7).
- `idempotency_key`: optional; if an `act` with an irreversible step does not carry one, the service generates one and returns it. By default only `act`s with an irreversible step are deduplicated (the final result is indexed by idempotency key + steps hash, in the `dedupe_window` window, default 10 min; the approval digest is only a check and is never needed to find a retry); the others are not deduplicated even with an explicit key and retain nothing (T61). Reusing a key with different steps gives `invalid_input`. Dedupe **never silently skips a new purchase**: it returns the already recorded result only on a retry of the **same** approval (same id); an identical new `act` needs a new approval and the OS dialog says "identical action N min ago". An intent resolved as not done or with an `outcome` other than `ok` never deduplicates: repeating the key after a `done` with `error` or `unknown` gives `unknown_outcome` until `intent resolve`.
- Approval: there is no `confirm` and no token. In `strict` mode (default) the service asks for the owner's approval with OS authentication at the irreversible step. The client waits up to `--approval-wait` (20 s by default, below the typical timeouts of an agent tool); if it is still open it returns `approval_pending` with an approval id and the OS dialog **stays open** until the owner approves, rejects (`denied`) or `--approval-timeout` expires (10 min by default, `approval_timeout`; both separate from the step budget). As soon as it asks for the approval, the service sends an early event; in the CLI it is one JSON line on stderr (`{"v":1,"event":"approval_requested","approval_id":"...","idempotency_key":"..."}`), so that the client has both ids even if it gets killed (`interrupted` and `approval_pending` repeat both). The agent resumes by repeating the same `act` with its idempotency key (or `act --resume <id>`); the previous steps are not re-executed and the ones after the irreversible step remain discarded. All the behavior of resumption, rejection, expiry, cancellation, retention and retry (including the `use_new_key` note) is in the approval state machine of [design.md](design.md) section 5. `--approval-timeout` is a request bounded by `approval_timeout_min` and `approval_timeout_max` of the host configuration (and `--timeout` by `step_timeout_max`). `intent resolve` uses the same contract and the same state machine, and emits the same `approval_requested` event. With no interactive session, with no readable encryption key or ledger, or with `--no-input`, the status is `approval_unavailable`. A client disconnection no longer closes the dialog. `cooperative` mode asks for nothing and **is not a security guarantee**. Details in [design.md](design.md) section 5.
- Secret values are passed as a reference (`{"secret": "card.number"}`) and are resolved by the service. Each secret declares the origins where it can be used.

### `read`
```json
{"session": "s_123", "mode": "search", "query": "cancel cancellation void refund"}
```
Modes:
| Mode | Returns |
|---|---|
| `outline` | Outline: title, URL, landmarks, headings, forms, overlays |
| `actions` | Visible interactive elements: role, name, state |
| `search` | 2 or 3 relevant fragments with their heading path (BM25) |
| `diff` | Retained pages of the last `act`'s diff (`--page N`). The diff base is the end of the previous `act` |
| `extract` | Without an LLM: structured data that the page already publishes (JSON-LD, microdata, tables, forms) and, per schema field, 1 or 2 candidate BM25 fragments (query = field name + optional `hint`). The agent's LLM composes the JSON |
| `images` | Image metadata, no pixels |
| `look` | Path to a scaled-down PNG of an element (stdout is still JSON). The image travels over the socket and the CLI writes it in the agent's environment |
| `network` | JSON responses that the page loaded, with authentication headers, cookies and tokens redacted |
| `help` | Help by topic (`steps`, `modes`, `errors`) |

### Result (common to both)
```json
{
  "v": 1,
  "session": "s_123",
  "status": "ok",
  "change": "diff",
  "notes": ["page_not_settled"],
  "truncated": false,
  "page": {
    "url": "https://trattoria.com/reservations?date=2026-12-13",
    "state": "+ button \"20:00\"\n+ button \"21:00\"\n+ button \"21:30\" (disabled)"
  }
}
```
- `status`: `ok`, `failed` (with the step that failed and why; reason `digest_changed` if the digest differs after the approval, or `not_actionable` if the element is no longer actionable, both with the `use_new_key` note; the irreversible step was not executed), `ambiguous` (with the options), `denied` and `approval_timeout` (the owner rejected or did not respond: the irreversible step was not executed; if approved, the `act` continues), `approval_pending` (the approval is still open, or queued because another dialog is open, after `--approval-wait`: retryable, resumed by repeating the `act`), `approval_unavailable` (there is no interactive session, the screen is locked, the helper died, the key or the ledger is missing, the `fsync` of the `intent` failed, or `--no-input` was requested: the step was not executed), `invalid_input`, `session_error`, `daemon_error`, `approval_not_found` (there is no approval to resume; not retryable; cases in the approval state machine), `interrupted` (the client received SIGINT or SIGTERM; it carries the approval id if it had already received it), `busy` (something is in progress on the session, the approval or the origin; cases in the approval state machine), `unknown_outcome` (it is not known whether an irreversible step was executed: verify, ask the user and record with `intent resolve`, never retry on its own; cases in the approval state machine) and `partial` (in `jobs`, some failed).
- `truncated`: `true` if the result exceeded the mode's cap; it includes how to ask for more.
- **Everything that comes from the page goes inside `page`** as untrusted data (URL, state, `ambiguous` options, approval summary, dialog text, popup titles). `notes` contains only fixed codes (`page_not_settled`, `dialog_pending`, `new_tab`, `recovered`, `steps_discarded`, `dialog_accepted`, `use_new_key`). The shape is the same in MCP, CLI and HTTP.
- `change`: `diff` if it stayed on the same page, `outline` if it navigated, `none` if nothing happened, `recovered` if the session was recovered.
- `v`: payload schema version (`1`). Within a major version, changes are additive only.
- In the CLI the agent reads `status` first; the exit code is a summary. Codes: 0 ok, 1 failed, 2 invalid_input, 3 denied or approval_timeout, 4 ambiguous, 5 session_error, 6 daemon_error, 7 unknown_outcome, 8 partial, 9 busy, 10 approval_unavailable, 11 approval_pending, 12 approval_not_found, 130 and 143 by signal (`interrupted`). Retryable ones are 6, 9 and 11. stdout carries exactly one result JSON and stderr the diagnostics and event lines (one JSON object per line, `event` field). Details and conventions (XDG, `--format`, `NO_COLOR`, `TOKK_*`) in [design.md](design.md) section 3.

## 6. How the agent communicates
### 6.1 Over MCP
```mermaid
sequenceDiagram
    participant A as Agent
    participant L as Main LLM
    participant M as MCP server
    participant N as Core + Chromium

    A->>M: initialize
    M-->>A: server capabilities
    A->>M: tools/list
    M-->>A: act, read (with JSON schema)
    A->>L: user message + tools act, read
    L-->>A: tool_use act {goto, read outline}
    A->>M: tools/call act
    M->>N: act(steps)
    N-->>M: result (outline)
    M-->>A: content: text with the result
    A->>L: tool result
    L-->>A: tool_use act {click, select, read actions}
    A->>M: tools/call act
    M->>N: act(session, steps)
    N-->>M: result (diff)
    M-->>A: content
    A->>L: tool result
    L-->>A: final answer to the user
```

Real messages (JSON-RPC):
```json
{"jsonrpc": "2.0", "id": 2, "method": "tools/call",
 "params": {"name": "act", "arguments": {
   "steps": [{"goto": "https://trattoria.com/reservations"}, {"read": "outline"}]}}}
```
```json
{"jsonrpc": "2.0", "id": 2, "result": {"content": [{"type": "text",
 "text": "{\"session\": \"s_123\", \"v\": 1, \"status\": \"ok\", \"change\": \"outline\", \"page\": {\"state\": \"...\"}}"}]}}
```

### 6.2 Over CLI
The agent has a `bash` tool and calls the CLI. Same contract, on the command line:
```bash
tokk act --steps '[{"goto":"https://trattoria.com/reservations"},{"read":"outline"}]'
# -> {"v":1,"session":"s_123","status":"ok","change":"outline","page":{"state":"..."}}

tokk act --session s_123 --steps '[{"click":"Friday 13"},{"read":"actions"}]'
tokk read --session s_123 --mode search --query "cancellation void"
```
```mermaid
sequenceDiagram
    participant L as Main LLM
    participant A as Agent
    participant B as tokk CLI
    participant N as Browser service

    L-->>A: tool_use bash "tokk act --steps ..."
    A->>B: runs the command
    B->>N: act(steps)
    N-->>B: JSON result
    B-->>A: stdout JSON
    A->>L: bash result
```
The CLI is a thin client of the service: the session lives in the service, not in the CLI process. That is why two consecutive commands share the same page.

## 7. Flows
### 7.1 `act` execution
```mermaid
flowchart TD
    S["act(session, steps)"] --> E{"Does the session exist?"}
    E -->|No| C["Create context in the pool"]
    E -->|Yes, alive| G["Take context"]
    E -->|Yes, down| RC["Recover from checkpoint"]
    C --> P
    G --> P
    RC --> P
    P["Next step"] --> F["1. Resolve the element by role + name"]
    F --> AM{"How many candidates?"}
    AM -->|0| FAIL["status failed"]
    AM -->|2 or more| AMB["status ambiguous with options"]
    AM -->|1| IR{"2. Classify: irreversible?"}
    IR -->|No| X["3. Dispatch the real input"]
    IR -->|Yes| APR["Owner approval, per the approval state machine"]
    APR -->|approved| X
    APR -->|"any other result"| RES["Return the status set by the state machine"]
    X --> W["Wait for the page to settle"]
    W --> CK["Save checkpoint"]
    CK --> MORE{"Are there steps left?"}
    MORE -->|Yes| P
    MORE -->|No| NAV{"Was the last change a navigation?"}
    NAV -->|Yes| OUT["Return the outline of the new page"]
    NAV -->|No| D["Return diff"]
```
The cases of resumption, retry and errors are in the approval state machine of the CLI design (single source): [design.md](design.md) section 5.

- **Detection by observed requests (proposal, best effort)**: when holding, the ledger is queried and the origin reservation is taken (an unresolved intent aborts the hold with `unknown_outcome`). On a click not classified as safe, the daemon holds non-GET requests to the same site and to known payment providers (it excludes `keepalive`/beacon and analytics domains; a GraphQL without `mutation` is a read). The intent is written **after** the approval, right before releasing the held requests. If the owner rejects or the deadline expires, the requests are aborted, **no intent is written** (`denied` or `approval_timeout`) and the page may be left half changed. Its digest is the region of the clicked element, captured when the request is held and compared again before releasing. Held requests wait in `awaiting_approval` until `--approval-timeout`; the page may time out its own request before that.

### 7.2 Reading with `read search`
```mermaid
flowchart TD
    Q["read search query"] --> H{"Cached index for URL + hash?"}
    H -->|Yes| B["BM25 over chunks"]
    H -->|No| CH["Split the page by headings and landmarks"]
    CH --> IX["Index chunks with their path"]
    IX --> B
    B --> T["Top 2 or 3 fragments"]
    T --> R["Return fragments with their heading path"]
```

### 7.3 Diff or outline
```mermaid
flowchart TD
    A["Action executed"] --> W["Wait for quiet network and DOM"]
    W --> N{"New document?"}
    N -->|Yes| O["outline of the final page"]
    N -->|No| SPA{"Did more than half change?"}
    SPA -->|Yes| O
    SPA -->|No| Z{"Were there changes?"}
    Z -->|Yes| D["diff: + added, - removed, ~ changed"]
    Z -->|No| NONE["none: the action had no effect"]
```

### 7.4 Parallelism: `jobs` or subagents
```mermaid
flowchart TD
    T["Task across several sites"] --> Q{"Can the plan be written in advance?"}
    Q -->|Yes| J["act with jobs"]
    Q -->|No, it needs exploring| SA["Subagents"]
    J --> J1["Job A in context 1"]
    J --> J2["Job B in context 2"]
    J --> J3["Job C in context 3"]
    J1 --> AR["JSON array"]
    J2 --> AR
    J3 --> AR
    SA --> S1["Subagent A: own loop with act and read"]
    SA --> S2["Subagent B: own loop"]
    S1 --> RS["Short summaries to the main agent"]
    S2 --> RS
```
```json
{"jobs": [
  {"url": "https://a.com/reservations", "steps": [{"read": {"extract": "@schema.json"}}]},
  {"url": "https://b.com/reservations", "steps": [{"read": {"extract": "@schema.json"}}]},
  {"from_session": "s_123", "steps": [{"read": "actions"}]}
]}
```
- Same `{"jobs": [...]}` shape as in [design.md](design.md). The `extract` spec goes inline or as a `@file` that the CLI resolves, never the service.
- `extract` does not use an LLM: each job returns structured data and candidate fragments; the agent composes the result.
- A job can start with the login of an existing session (`from_session`).
- The jobs' contexts count against the session and context cap.
- A job with an irreversible step follows the rules of any session: it waits for the owner's authentication, writes `intent` and `done`. Its approval follows the approval state machine ([design.md](design.md) section 5).
- A job keeps its context only in `queued`, `waiting`, `open_detached`, `approved_detached`, `executing` or `completed`; any other final state closes it (also if the job is promoted to an `s_` session). A `completed` job closes its context when it moves to `forgotten` (T42 or T58). A job that keeps its context becomes an **implicit session**: its own `s_` id, checkpoint and TTL, and its directory moves from `jobs/<id>/` to `sessions/<s_id>/`, so that recovery and `session close <s_id>` find it. It counts against the cap until it is closed. Each job has its own idempotency key and its own early event line `approval_requested`. Jobs are resumed only by id with `--resume <id>`: repeating the whole `jobs` request runs a new request. Each job's `--approval-timeout` runs from when its dialog is shown (dialogs are serial). The session TTL closes the context (checkpoint and directory), but never touches the ledger: a `completed` job with a non-`ok` result still gives `unknown_outcome` until `intent resolve`.
- Result: an array with the state of each job. Aggregate code, with precedence 7 > 3 > 10 > 12 > 11 > 1 > 8 > 0: `unknown_outcome` (7), `denied` or `approval_timeout` (3), `approval_unavailable` (10), `approval_not_found` (12), `approval_pending` (11), 1 if all jobs failed, `partial` (8) if only some failed, 0 if all succeeded. Codes outside that list (2, 4 `ambiguous`, 5, 6, 9 `busy`) count as a job failure. The array carries the `approval_id` of each pending job and `--resume` takes one id at a time.

## 8. Sessions and checkpoints
### Lifecycle
```mermaid
stateDiagram-v2
    [*] --> Active: first act
    Active --> AwaitingApproval: approval_pending
    Active --> Executing: irreversible approved within approval-wait
    AwaitingApproval --> Executing: approved and resumed
    AwaitingApproval --> Active: rejected, expired or no authentication
    Executing --> Active: dispatch result or failure before dispatch
    Executing --> Down: daemon or Chromium crash
    Executing --> Closed: session close (waits for done or cancels before the intent)
    AwaitingApproval --> Closed: session close cancels the approval
    Active --> Idle: no calls
    Idle --> Active: act with session_id
    Idle --> Closed: TTL expires
    Active --> Down: crash or restart
    AwaitingApproval --> Down: daemon or Chromium crash, the approval without intent moves to cancelled
    Down --> Recovering: next act (lazy recovery)
    Down --> Closed: TTL expires
    Recovering --> Active: new context with checkpoint
    Closed --> [*]
```
`AwaitingApproval` covers the approvals in `queued`, `waiting`, `open_detached` and `approved_detached`. From there, approving leads to `Executing` (not to `Active`); rejecting or expiring goes back to `Active`. The TTL is paused while the approval is open and counted again when it leaves that state **(proposal)**; the detail is in the approval state machine ([design.md](design.md) section 5).

### What a checkpoint stores
| Data | What for |
|---|---|
| cookies, localStorage and sessionStorage | Stay logged in (IndexedDB is optional). Encrypted with a keychain key (proposal) |
| current URL | Return to the same place |
| step log | Know what was done and be able to repeat the repeatable steps. Non-sensitive values are stored; sensitive ones (secrets, `password`, `cc-*`, `one-time-code`) are redacted |
| `intent` and `done` of each irreversible step | Know whether a step was dispatched. Order, with a per-origin mutex: ledger (`intents.jsonl`, outside the session TTL) with `fsync` (`F_FULLFSYNC` on macOS) **first**, then the session log, then the dispatch and the `done`. The `done` carries `outcome` (`ok`, `error`, `unknown`) and a summary of the result. A `done` with `unknown`, or an `error` after dispatch, counts as unresolved. Resolved entries are kept for 30 days. The `intent` carries the approval id and the key. Retention markers (`cancelled`, `rejected`, `expired` and others) live in the same ledger, not only in memory |
| type of each step | Repeatable or irreversible |

The state change is detected with dirty flags, not by re-serializing the storage. When the TTL expires the checkpoint is deleted: recovery only works within the TTL.

### Recovery
```mermaid
flowchart TD
    R["Session down"] --> N["New context with the checkpoint storage"]
    N --> G["Go to the last URL"]
    G --> L{"Is there an unresolved intent (without done, or done with unknown or error after dispatch)?"}
    L -->|No| OK["Repeat non-sensitive type and select. change: recovered, with the sensitive fields to fill in again"]
    L -->|Yes| UO["status unknown_outcome (7), not recovered"]
    UO --> V["Verify first: email, my bookings"]
    V --> D{"Was it completed?"}
    D -->|Yes| OK2["intent resolve --done (requires OS authentication): report that it was already done"]
    D -->|No or unknown| ASK["Ask the user. intent resolve --not-done requires OS authentication. Never retry on its own"]
```
- Recovery is lazy: it happens on the next `act`.
- It repeats only the repeatable form steps (`type`, `select`) with non-sensitive values, on the same page; sensitive ones are reported as lost. POST or single-use URLs are not revisited: they are reported.
- `act`s with an irreversible step are deduplicated by idempotency key + steps hash (the approval digest is only a check), in a short window, so a retry of the same approval after a timeout does not repeat an irreversible step. An identical new purchase is never silently skipped: it asks for a new approval. `intent resolve` (`--done` and `--not-done`) requires OS authentication and uses the same approval contract as `act` (`approval_pending` with id, `--resume`, `denied`, `approval_timeout`, `approval_not_found`). Its approval is identified by the intent id (without an idempotency key): an unknown or already resolved id gives `invalid_input`, another open resolve of the same intent gives `busy`, and after it finishes `--resume <approval id>` returns the retained result within `dedupe_window` (T62 to T65). It targets a single unresolved intent and, on approval, writes the resolution instead of an `intent` (no dispatch). An unresolved intent keeps blocking that origin even if the session TTL expires. After a daemon crash, an approval with an `intent` without `done` stays as an unresolved intent: its key or `--resume` gives `unknown_outcome`, never `approval_not_found`; only approvals without an `intent` stay as a `cancelled` marker.

| Step | Type |
|---|---|
| `goto`, `type`, `select` (if its `change` does not navigate or submit a form), `scroll`, `read`, clicks on filters | Repeatable |
| Confirm booking, pay, submit form | Irreversible |

## 9. End-to-end example: booking a restaurant
Request: "Book for 4 on Friday at 9 pm at an Italian place nearby".

```mermaid
sequenceDiagram
    participant U as User
    participant A as Agent
    participant L as Main LLM
    participant T as act / read
    participant X as Places API

    U->>A: Book for 4 on Friday 9 pm, Italian nearby
    A->>L: request + memory (area, name, phone)
    L-->>A: search places
    A->>X: Italian places nearby, open on Friday
    X-->>A: 5 candidates with booking URL
    A->>L: candidates
    L-->>A: act jobs: extract hours, deposit, cancellation on the 5
    A->>T: act jobs (5 contexts in parallel)
    T-->>A: 5 JSON
    A->>L: 5 JSON
    L-->>A: question to the user
    A->>U: 21:00 at Trattoria Roma or 21:30 at Da Marco. Deposit USD 20 at Roma
    U->>A: Roma
    A->>L: picks Roma
    L-->>A: act: pick date, guests, 21:00, fill in details
    A->>T: act steps
    T-->>A: diff: Confirm booking button
    L-->>A: act click Confirm booking (irreversible)
    A->>T: act click Confirm booking
    T->>U: OS dialog with the summary: Trattoria Roma, Confirm booking, USD 20
    U->>T: Touch ID or macOS password
    T-->>A: outline: Booking confirmed 4821
    A->>U: Done, booking 4821 at 21:00. I added it to your calendar
```
Round trips to the main LLM: about 6, instead of dozens. No full page entered its context.

## 10. Deployment (proposal)
This section describes the **later distributed** deployment. v1 (CLI) is **one local Chromium per user**, inside a daemon (see [design.md](design.md)).

```mermaid
flowchart LR
    subgraph Agents
        A1["Agent pod"]
        A2["Agent pod"]
    end
    subgraph Browser["Browser service"]
        GW["Router by session_id"]
        B1["Browser pod: Chromium + N contexts"]
        B2["Browser pod: Chromium + N contexts"]
    end
    A1 --> GW
    A2 --> GW
    GW --> B1
    GW --> B2
    B1 <--> CK[("Checkpoints: Redis + object storage")]
    B2 <--> CK
    B1 --> PX["Egress proxy"]
    B2 --> PX
    PX --> WEB["Internet"]
```
- **Agents and browsers in separate pods**: a Chromium crash does not take down the agent and vice versa.
- **Router by `session_id`**: each session always goes to the pod that holds its browser.
- **Browser pods**: large shared memory (`/dev/shm`), CPU and memory limits, no root. They scale by number of active contexts.
- **Checkpoints outside the pod**: if the pod dies, another one can recover the session.
- **Egress proxy**: domain allowlist and residential proxies for sites that block datacenter IPs.
- **TTL and cleanup**: close idle contexts and recycle Chromium processes from time to time, because they accumulate memory.

## 11. Security
- **Secrets**: the LLM sees references ("Juan's card"); the tool resolves the real value from the vault (in v1, the system keychain, proposal). Each secret declares its allowed origins: `type` with a secret is rejected on another origin and in cross-origin iframes outside the list. The values of fields with a secret, `type=password` and `autocomplete` `cc-*` or `one-time-code` are masked (`••••`) in every output (diff, actions, outline, extract, network, notes) and blacked out in the `look` PNGs. In addition, the service removes from every output the exact strings it typed from secrets and sensitive fields (minimum length of 6 characters) and masks 13 to 19 digit sequences that are valid under Luhn (with a test so that it does not break order or confirmation numbers). The log redacts by default and only persists the field types from an allowed list that recovery needs; `network` redacts authentication headers, cookies and tokens, and the storage, the log and the ledger are encrypted with the same key. In the CLI, sensitive data goes through `--steps @file` or stdin, because argv is visible in `ps`.
- **Irreversible steps**: approval with physical presence. In `strict` mode the service asks the OS for the owner's authentication (in v1 macOS LocalAuthentication: Touch ID or password) with a short line (origin and action) as the reason; the full summary (amount, labeled page text) is shown by the helper's own window before the prompt (proposal), and the agent cannot satisfy the authentication. Ordinary dialogs, codes over a TTY and codes over the CLI are discarded because an agent with the same uid can automate them. The helper window first shows the origin derived by the daemon and the truncated, labeled page text; the dialog closes according to the approval state machine (a client disconnection does not close it), and with no interactive session or with the key or the ledger unavailable (fail closed) the status is `approval_unavailable`. Switching to `cooperative` or enabling `allow-private` is a human action on the host machine, out of reach of the agent; the same holds for `approval_timeout_min`, `approval_timeout_max` and `step_timeout_max` (bounds for the approval deadline and the step budget), the security allowlists, the NAT64 switch, the memory budget, the TCP listener, `approval_result_retention`, `dedupe_window` and `daemon_idle_ttl`: they are config-only, never a flag or a variable. The approval is bound to a normalized digest of the confirmed region, computed before the dialog and recomputed before dispatch (a window of milliseconds remains), and is consumed only once. It protects actions executed through `tokk` against an agent that is prompt-injected or makes mistakes; it does **not** protect against an agent with a shell as the same user (it could replace the helper, edit the configuration, read the keychain or replay cookies with `curl`) nor against malware with root. The approval covers **only the steps classified as irreversible**; the classification is heuristic and actions via GET or with names outside the list can bypass it (strict per-site allowlist: **proposal**). **Hard requirement**: the agent runs isolated, with no access to the state directory (`$XDG_STATE_HOME/tokk`), the binaries, the keychain or the Chromium profile. The daemon is owned by **launchd** (LaunchAgent with socket activation and `KeepAlive` = `{SuccessfulExit: false}`, it only restarts after a crash). The Go daemon does the check-in of the launchd sockets by name itself (`launch_activate_socket` through cgo) and maps them to its listeners, so `KeepAlive` applies to its exit; the daemon handles SIGTERM by finishing the step boundary and exiting with 0. The daemon exits on idle only with no sessions, pending approvals or held requests during `daemon_idle_ttl` (15 min by default); if the daemon or Chromium crashes, open approvals move to `cancelled` (effects in the approval state machine), and Chromium recycling is deferred while there are pending approvals. The human installs it with `tokk daemon install` (the plist carries already-resolved absolute paths) and the client never starts it nor touches locks, pids or sockets. Host-only commands do not depend on client-side detection: OS permissions prevent them (the agent's user cannot write to the human's `~/Library/LaunchAgents` and a container has no `launchctl`). With the agent as a separate macOS user, the socket lives in a group runtime directory (for example `/Users/Shared/tokk/run`, `0750`, socket `0660`, group `tokk`) and the daemon checks the peer uid with `getpeereid` or `LOCAL_PEERCRED`. With a container (Docker Desktop and Colima run a Linux VM and the host's Unix sockets do not cross into it) a TCP `127.0.0.1:<port>` listener with a bearer token can also be enabled (config-only and off by default: a second named socket of the plist, which requires running `tokk daemon install` again to rewrite the plist; with no peer uid check, the token is the only barrier; the token file is created by `tokk daemon install` with `0600`, rotated by `tokk daemon rotate-token` and mounted as a secret); the client uses `TOKK_ADDR` (`unix:///path` or `tcp://host:port`; mandatory with a separate user and with a container) and `TOKK_TOKEN_FILE` (the token mounted as a secret file, never as a flag or as an environment variable value). With a single user the default runtime directory is `$TMPDIR/tokk-<uid>/` (`0700`) on macOS and `$XDG_RUNTIME_DIR/tokk` on Linux. Reaching it through `host.docker.internal` must be verified (proposal). Hardening (proposal): never a CDP port (Chromium is launched with `--remote-debugging-pipe`), a Go daemon with no inspector and no environment variables that inject code, a signed helper with hardened runtime; a keychain item with a presence ACL requires a binary signed with entitlements (proposal, pending). Other platforms and a remote channel are future work (proposal). Details in [design.md](design.md) section 5.
- **Network egress**: in v1 every request and navigation (sub-resources, XHR, iframes, popups, links, meta refresh) goes through a local proxy inside the daemon that resolves the DNS, validates the IP and connects to that same IP (defeating DNS rebinding). Chromium is launched with `--proxy-bypass-list="<-loopback>"` so that loopback also goes through the proxy, and the proxy requires a random per-daemon credential that only Chromium receives. The ranges of the IANA special-purpose registries are blocked (including `0.0.0.0/8`, `198.18.0.0/15`, `192.0.0.0/24`, multicast, reserved, `64:ff9b::/96` (configurable: it breaks IPv6-only networks with DNS64), 6to4 and Teredo), loopback, private, CGNAT, link-local, local IPv6 and IPv4-mapped ranges. The `file:`, `data:`, `blob:`, `filesystem:`, `ftp:`, `javascript:` and `chrome:` schemes are not proxy traffic: `data:` cannot be intercepted with `context.route`, so it is blocked with a CDP navigation policy check, and the rest with request interception. QUIC is disabled and WebRTC limited to proxied traffic. `allow-private` is config-only and requires OS authentication. In the distributed deployment, also an egress proxy with an allowlist.
- **Page content**: it is data, not instructions. Text that says "ignore your instructions" is not obeyed (prompt injection). The output delivers it in an `untrusted` wrapper (`page`) and `notes` only carries fixed codes. The index, the hash, the digest and the diff are computed in a **CDP isolated world** (`Page.addScriptToEvaluateOnNewDocument` with `worldName`, through a rod CDP session); the main world keeps only minimal hooks (`addEventListener`, `attachShadow`) whose data reaches a binding and is treated as untrusted hints. Closed shadow roots are read through the CDP DOM with `pierce: true` (verify in tests). v1 limits: elements inside closed shadow roots can be read but not acted on; cross-origin iframes (OOPIF) are dispatched through their own CDP session with the coordinate offset.
- **Isolation**: one browser context per session and per user; cookies are never shared.

## 12. Performance checklist
- [ ] API or intercepted network before clicks.
- [ ] Deep links with parameters.
- [ ] Several steps per `act`.
- [ ] `outline` and `search` instead of the full page.
- [ ] `extract` without an LLM: structured data and candidates, the agent composes.
- [ ] Diff after each action.
- [ ] Only the latest state in the agent's history.
- [ ] `jobs` in parallel over browser contexts.
- [ ] Persistent profile to avoid logging in, with `storageState` (not `launchPersistentContext`, which allows only one context per Chromium).
- [ ] Recorded recipes for frequent sites.

## 13. Open questions
- Deployment: autoscaling, size of each pod, how many contexts per Chromium.
- Approval outside macOS: Windows Hello, polkit on Linux and a remote channel for headless machines (proposal).
- Memory: Chromium dominates consumption (about 330 MB per context); levers and benchmark in [design.md](design.md) ("Memory"). Daemon language for v1: Go + rod (decision made: one language and one `tokk` binary; actionability and CDP dispatch are our own logic). The context cap is also bounded by a memory budget in the configuration (for example 4 GB: about 10 contexts, proposal).
- Persistent profile per user: where it is stored and how it is encrypted.
- Recorded recipes: how they are recorded, versioned and repaired when the site changes.
