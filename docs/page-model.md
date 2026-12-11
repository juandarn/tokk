# Page model and views

How `tokk` understands a page well enough for **any** web task an agent might do, at a bounded cost in latency and tokens. This document replaces the per-issue fixes proposed in #11, #12, #13, #18, #21, #22, #23 and #24 with one architecture. The approval rules in [design.md](design.md) section 5 do not change: refs and views feed the same classification, which runs after the element is resolved.

Status: **proposal**. Nothing here is implemented. Measured numbers come from the eval corpus baseline (`test/corpus/RESULTS.md`, branch `feat/eval-corpus`, 56 sites, tokk `e662fcf`), the read benchmark (`test/perf/RESULTS.md`, branch `feat/perf-bench`, 8 sites) and the page-understanding research run (same 8 sites, Chrome 158, Apple M5). Numbers marked **target** are goals that the corpus and the benchmark must confirm (section 8).

## 0. Baseline: where recall is lost

The corpus misses 74 of 174 key actions (recall 57.5% over all sites, 82.0% over sites that returned a page; median tokens-to-find 665). Attributing every miss to its cause:

| Cause | Sites | Actions lost | Share of misses | Fixed by |
|---|---|---|---|---|
| Load timeout at 30 s (`failed` 12, `partial` 2) | 14 | 41 | 55% | Readiness (section 5) |
| `http_403` (ebay, oracle, stackoverflow) | 3 | 12 | 16% | Identity (section 6) |
| `ok` with an **empty outline** (amazon, target, temu) | 3 | 10 | 14% | Identity and the empty-model rule (section 5) |
| `network_error` (yandex) | 1 | 3 | 4% | Not tokk's: reported as is |
| Page read, action not found (5 search inputs, 2 logins, 1 consent) | 6 | 8 | 11% | Names and clickables (section 3.1) |

**Readiness and identity are worth 63 of 74 misses; naming is worth 8.** The ground truth itself was taken with a user agent without `HeadlessChrome` and a longer wait (load plus 3 s), which is direct evidence that both levers reach those actions. The milestones (section 10) are ordered by this table.

## 1. Task catalog

"Everything" is defined by these tasks. Each row says what the agent must perceive and do; the last column names the requirements of section 2 that the row creates.

| # | Task | Must perceive | Must do | Needs |
|---|---|---|---|---|
| T1 | Compare a product's price across 5 shops | Result items with title, price (current and previous), rating, primary link with href | Search, open a product, go back, next page | R2 R3 R4 R10 R11 R18 |
| T2 | Apply to a job: multi-page form with a CV upload | Fields with labels, required and invalid state, validation messages, step indicator ("2 of 4"), file inputs | Type, select, check, upload a file, next, review | R1 R7 R8 R14 |
| T3 | Research a long article or docs page | Main content as readable text with headings, tables and links, without nav and footer | Read section by section, search for a term, follow a link | R4 R5 R6 |
| T4 | Search flights: date pickers and autocomplete comboboxes | Combobox state, the suggestion list that appears after typing, calendar grid with disabled days, fare items | Type, pick a suggestion, pick dates, read result items | R3 R7 R8 R16 |
| T5 | Fill a government form | Long form split in sections, conditional fields that appear, errors after submit, a final PDF | Fill, fix errors, submit, download the receipt | R7 R8 R14 R19 |
| T6 | Use a logged-in web app (mail, dashboard) | Inbox rows as items, unread state, toolbars of icon buttons, panels that open in place | Open a row, reply, archive, switch views without reloads | R1 R3 R8 R13 R16 + session checkpoints (#17) |
| T7 | Read an infinite-scroll feed | Items that arrive while scrolling, including virtualized lists that drop old rows | Scroll until N new items, continue from where it stopped | R3 R15 |
| T8 | Extract a table or a grid of data | Header and rows, row count, pagination of the table | Read all rows in chunks, sort or filter | R4 R5 |
| T9 | Work in an SPA with client routing | Route changes without a new document, content swapped in place | Click, read what changed, keep refs that still exist | R1 R8 R10 |
| T10 | Act inside iframes and shadow DOM | Controls inside same-origin and cross-origin frames and inside web components | Type and click there as if it were the top page | R12 |
| T11 | Get past modal, cookie and consent walls | The overlay that blocks the page, its buttons, whether it blocks everything | Accept or reject, then read the real page | R9 |
| T12 | Paginate a listing | "Next" and page links, the current page, total results | Go to page N, read items of each page | R2 R3 R4 |
| T13 | Download a file (invoice, statement, PDF) | The download link or button, the file once saved | Trigger, receive the file in the agent's environment | R14 |
| T14 | Multi-tab and popups (OAuth, 3DS) | That a new tab or popup opened, its content, when it closes | Switch to it, log in, return to the opener | R13 |
| T15 | Canvas or map-heavy page | Whatever the page exposes in the DOM next to the canvas (list panel, labels); that the canvas itself is opaque | Use the DOM controls, or take a `look` image for a multimodal agent | R19 |
| T16 | Hit a captcha | That it is a captcha, not content | Stop with a reason, hand off to the owner | R9 R19 |
| T17 | Pay at checkout | Order summary, total, card fields (masked), the pay button | Fill with secret refs, click pay, wait for Touch ID | R1 R7 R17 |
| T18 | Run one plan on 10 sites in parallel (`--jobs`) | Per-site items or extract results | Same steps on each site, one result array | R18 + every row above |
| T19 | Answer "is X on this page?" on a huge page | Matching fragments with their heading path, also below the fold and in collapsed sections | Query, then act on the hit | R6 |
| T20 | Use a menu that opens on hover or a disclosure | The submenu that appears, `expanded` state | Hover or click to open, pick an entry | R8 R16 |

## 2. Requirements

| Id | Requirement |
|---|---|
| R1 | **Refs** shared by `read` and `act`, stable across reads of the same document, with explicit stale detection. Name targeting keeps working. |
| R2 | Every link carries its **href** (absolute, origin-relative when same-origin). |
| R3 | **Repeated structures** (results, rows, cards, feed posts) are grouped as items with short text, price, rating and primary link. |
| R4 | Views fit a **token budget**, fold what does not fit, and page or expand **without reloading**. |
| R5 | **Readable text** of the main content, with tables as rows, paged by section. |
| R6 | **Query-driven search** over the whole model, including below the fold and collapsed content. |
| R7 | **Forms**: label, type, value (masked when sensitive), required, invalid and its message, options, combobox popup, date and file inputs, step indicator. |
| R8 | Every `act` returns a **diff** with refs; overlays and live regions (alerts, errors) first. |
| R9 | **Walls** (consent, login, captcha, block) are detected and named with fixed codes. |
| R10 | **Readiness**: one rule for every site, partial results with a note instead of a timeout. |
| R11 | **Honest identity**: the real Chrome user agent without "Headless", the user's locale. No evasion. |
| R12 | **Frames and shadow DOM** merge into one model; refs work across them. |
| R13 | **Tabs and popups** each have a model; the active tab is explicit. |
| R14 | **Files**: upload from the agent's environment, downloads returned to it. |
| R15 | **Growth by scrolling**: new items append to the model and a cursor continues. |
| R16 | **Non-semantic clickables** (div, img, span with handlers) are found. |
| R17 | **Payments approval unchanged**: a ref resolves to an element, then the same classification runs. |
| R18 | **Bounded cost** on huge pages and under `--jobs`. |
| R19 | **Honest limits** (canvas, captcha) return a reason, never a silent empty result. |

## 3. Architecture

```mermaid
flowchart LR
    subgraph Chrome["Chrome tab (per frame)"]
        PS["Page script in an isolated world: one pass, mutation log, dirty set"]
        AX["Chrome AX tree"]
    end
    subgraph Daemon["Daemon"]
        RD["Readiness: DCL + bounded settle"]
        PM["Page model: nodes, refs, groups, text blocks"]
        NC["AX name cache by backendNodeId"]
        SN[("Snapshots: frozen versions, LRU")]
        VW["Views: outline, items, text, search, forms, diff"]
        RS["Ref resolver for act"]
    end
    RD --> PS
    PS -->|"records + deltas"| PM
    AX -->|"names and states of emitted nodes"| NC
    NC --> PM
    PM --> SN
    SN --> VW
    VW -->|"envelope under a token budget"| CLI["CLI / MCP"]
    CLI -->|"act steps with @refs or names"| RS
    RS --> PM
    RS -->|"backendNodeId, actionability, Input.*"| Chrome
```

**The model lives in the daemon, not in the page.** Today `outline.js` (`tokk.js` after milestone 2) computes names in the page and returns a flat list per request. Moving the model to the daemon is what makes snapshots (paging without reload), refs bound to `backendNodeId` (a CDP concept), AX names (a CDP-only source) and a diff base that survives navigation possible. The page script keeps only what must run in the page: the single pass, the MutationObserver and the hooks. This supersedes "State inside the page" in [design.md](design.md) section 7: the BM25 index and the name indexes move to Go; the pass, the dirty tracking and the subtree hash stay in the page.

### 3.1 Sources and why

| Source | Gives | Cost (measured) | Use |
|---|---|---|---|
| Page script pass (isolated world) | Structure, visibility, viewport position, hrefs, form state, text blocks, `cursor:pointer`, shape signature for grouping | 0.37 ms (22 elements) to 25 ms (Wikipedia, 9,179 elements), linear | **Always**, once per document, then deltas |
| `Accessibility.getPartialAXTree` by `objectId` | Role, **accessible name**, states (checked, expanded, invalid, required), `backendDOMNodeId` | 0.12 to 0.35 ms per node (p50) | **Names of the nodes a view emits** and of resolved targets, cached |
| `Accessibility.queryAXTree` | Elements by accessible name and role, including closed shadow roots | 16 ms floor, 158 ms worst (Wikipedia links) | Fallback when a name target misses the cache |
| addEventListener hook (main world, untrusted hint) | Elements with click listeners | under 1 ms, adds 0 to 5% clickables | Candidates for R16 |
| `DOMDebugger.getEventListeners` | Listener check per node | 0.2 to 2 ms per node | Only for ambiguous clickable candidates, at most 20 per build |
| `Accessibility.getFullAXTree` | Whole AX tree | 1 to 28 ms on mid pages, **455 ms and 7.5 MB on Wikipedia** | **Not in the hot path.** Corpus ground truth only |
| `DOMSnapshot.captureSnapshot` | Layout of every node | 0.5 to 140 ms | **Not in the hot path.** Cost grows with the page and the pass already gives what views need |

**Names come from Chrome.** AX names handle CSS-generated text, layout-aware spacing ("Blanco 4.9 (113)" instead of "Blanco4.9 (113)", #24) and never invent a name; the hand-written heuristics disagreed with the AX tree on 58 of 196 HN entries and 127 of 209 MDN entries. Names are fetched **lazily**: only for nodes a view emits or a step targets, so the cost follows the budget, not the page size. The pass still computes a heuristic name per node, used only as the in-page index key before the AX name is known and as the fallback when the AX name is empty (#11).

### 3.2 The model

A **document model** exists per frame document, keyed by the frame's `loaderId`. Its nodes are only the elements worth naming, not the whole DOM:

| Kind | Examples | Fields |
|---|---|---|
| `landmark` | banner, navigation, main, complementary, contentinfo, search, form, region, dialog | role, name, subtree counts |
| `heading` | h1 to h6, `role=heading` | level, text |
| `control` | link, button, textbox, combobox, checkbox, radio, option, tab, menuitem, slider, file input, clickable | role, name, href, value, states, `inViewport`, `box` |
| `group` | repeated siblings (section 4.2) | shape signature, item count, item roots |
| `text` | paragraph, list item, cell, caption, pre | text (normalized), heading path |
| `table` | `<table>` and `role=grid` | header, row count |
| `opaque` | canvas, video, embed, closed frame | size, nearest label |

Each node keeps: its in-page sequence id (WeakMap in the page script), `backendNodeId` once resolved, frame, parent, document order, a 64-bit subtree hash (the order-independent Merkle hash of [design.md](design.md) section 7) and its AX name once fetched.

**Lifecycle.**
- **Build**: after readiness (section 5), the page script runs the pass and returns compact records. Same-origin frames and open shadow roots are walked in the same pass. Each cross-origin frame (OOPIF) gets its own isolated world through its CDP session and its records are attached under the `iframe` node.
- **Update**: the MutationObserver marks dirty subtree roots. At the next settle the daemon asks for a delta: the script re-walks only the dirty roots, O(C x depth). AX names of changed nodes are invalidated. If more than half of the nodes changed, or the document changed (`loaderId`), the model is rebuilt.
- **Snapshot**: the model is frozen into a **snapshot** at each settle point (end of a `goto`, end of an `act`, explicit `read`). Views always render a snapshot, never the live page, so every page of a view comes from the same state. A session keeps its current snapshot and the diff base; a daemon-wide LRU caps snapshot memory (config, default 64 MB).

**Bounds for huge pages.**
- The pass stops at 50,000 elements (about 140 ms by the measured slope) and returns a partial model with the `partial_model` note. Nodes are recorded in document order; what was not walked is reachable through `search` only after a scroll or expand re-walk.
- Text blocks are capped at 2 MB per document.
- Frames: at most 10 frames per tab are modeled; frames under 50 x 50 px or invisible are skipped (ads and trackers). A skipped frame stays as an `opaque` node.
- Lazy names: a view never fetches more AX names than it can emit, so a 50,000-element page costs the same name time as a 500-element page.

### 3.3 Refs

A ref is `@` plus a number, unique within a tab: `@12`. The daemon keeps `@12 -> {frame, loaderId, backendNodeId, role, name, nth}`.

- **Stable within a document**: a node keeps its number across reads, diffs and updates, because the number is keyed by `backendNodeId`. The agent can read once and act several times.
- **Shared by `read` and `act`**: every view prints refs; every step accepts a ref where it accepts a name (`{"click": "@12"}`, `{"type": ["@14", "Juan"]}`). Names keep working (`{"click": "Search"}`): they resolve through the name index first, and on a miss through `queryAXTree`.
- **Resolution** (also covers payments: the resolved element goes to the same classifier):

```mermaid
flowchart TD
    R["Step names @12"] --> D{"Same loaderId as the ref?"}
    D -->|No, navigated| ST["failed: stale_ref, page.closest lists candidates on the new page"]
    D -->|Yes| A{"backendNodeId still attached?"}
    A -->|Yes| F{"Role and name still match?"}
    F -->|Yes| ACT["Actionability, classify, dispatch"]
    F -->|"No, the element changed"| ST2["failed: stale_ref with the new name"]
    A -->|"No, re-rendered"| RB{"Exactly one node with the same role, name and nth?"}
    RB -->|Yes| NOTE["Rebind with note ref_rebound"] --> ACT
    RB -->|No| ST3["failed: stale_ref or ambiguous with candidates"]
```

A ref never crosses a navigation: if the document changed, the agent's view of the page is outdated and acting on a guess is how wrong purchases happen. Within the document, a re-rendered element (React, Vue) is rebound only when unambiguous. Elements in **closed shadow roots** become actionable: the AX tree reaches them and returns a `backendNodeId`, so `DOM.getBoxModel` and `Input.*` work as for any element **(verify)**, which lifts the v1 limit "read but not act".

## 4. Views

A view is a projection of one snapshot under a **token budget**. Tokens are estimated as bytes / 4 of the rendered text, the same estimator as the benchmark, so the budget is deterministic and testable.

| View | Returns | Default budget | Replaces |
|---|---|---|---|
| `outline` | Overlays, landmarks, headings, controls, groups summarized; folds for what does not fit | 1,500 | `outline` (60 lines per page) |
| `actions` | `outline` restricted to controls (the `-i` view) | 1,000 | `actions` |
| `items` | Rows of one or all groups: primary link and href, title, price, rating, short text, item actions | 2,000 | new (#13) |
| `text` | Main content as condensed markdown: headings, paragraphs, lists, tables as rows, links with refs | 3,000 | new |
| `search` | Top fragments for a query, each with heading path and refs | 800 | `search` |
| `forms` | Every form or form-like region: fields with state, errors, options, submit controls, step indicator | 1,500 | new |
| `diff` | Snapshot vs the diff base | 600 | diff |
| `extract` | Structured data (JSON-LD, microdata, tables, form values) and BM25 candidates per schema field, as in [design.md](design.md) section 7 | per field | `extract` |

`images`, `look`, `network` and `help` stay as in [design.md](design.md) section 3; they are not projections of the model.

### 4.1 How the budget is spent

Selection happens in priority order; rendering happens in document order, so the output reads like the page.

1. **Blocking overlays**: a modal dialog, a cookie or consent banner, a login wall. If one covers the page, it is rendered first and the rest is folded, because nothing under it is actionable.
2. **Header line**: title, URL, active tab, notes.
3. **Viewport**: controls and headings visible in the viewport.
4. **Main content**: the `main` landmark, or `article`, or the block with the highest text density when there is no landmark. Headings h1 to h3, groups summarized (first 3 items and the count), controls.
5. **Below the fold in main**: remaining controls and headings.
6. **Chrome**: navigation, banner, footer and complementary regions collapse to one fold line each (`nav "Primary" 42 links @3`).

Whatever does not fit becomes a **fold**: one line with the container's ref, role, name and counts. Folds are the lazy subtrees of the model.

**More without reloading.**
- `read --expand @3` renders that subtree under the budget (also as a step: `{"read": {"outline": "@3"}}`).
- `read --snapshot <id> --page N` serves page N of a deterministic partition of the frozen snapshot. With `-s`, paging reads the session's current snapshot and never navigates.
- `read <url>` without `-s` opens an **ephemeral session** (`t_` prefix, 120 s idle TTL, evicted first at the session cap) so its pages, expands and searches hit the same snapshot. An expired one answers `session_error` with reason `snapshot_expired`.
- Every truncated envelope carries `more` with the exact arguments for the next call.

### 4.2 Items

A **group** is a run of at least 3 siblings (or cousins in the same grid) with the same **shape signature**: the tag and role sequence of the first 3 levels, ignoring classes and text. `li`, `article`, `tr` and repeated `div` cards all qualify. Nested groups keep the outermost that has links.

For each item, deterministic fields:
- **Primary link**: the heading link, else the link with the longest name, with its href.
- **Title**: the primary link's AX name, else the first heading.
- **Price**: `itemprop=price` or a matching JSON-LD `Offer` first; else text matching a currency symbol or ISO code next to a number in the user's locale separators. Struck-through amounts (`<del>`, `<s>`, `line-through`) become `was`.
- **Rating**: `itemprop=ratingValue`, `aria-label` such as "4.9 out of 5", or a number followed by a count in parentheses.
- **Short text**: the remaining visible text, 120 characters.
- **Actions**: refs of the item's other controls (add to cart, upvote, comments).

Items are keyed by the item root's `backendNodeId`. On **infinite scroll** new items append to the group and an items cursor continues after the last item returned. Items that a **virtualized list** removes from the DOM stay in a per-session item log (at most 1,000 per group), so the agent can still list what it scrolled past.

### 4.3 Forms

For each `<form>`, or each cluster of fields without one:
- Fields in order with ref, role, AX name (label), type, value, `required`, `invalid` with the message (`validationMessage`, `aria-errormessage` or `aria-describedby` text), `disabled`, `readonly`. Sensitive values print as `••••` ([design.md](design.md) section 3).
- `select`: the selected option, the first 10 options and the count. `combobox`: `expanded`, and when open, the ref of the popup listbox and its first options, so autocomplete is "type, then read the options in the diff, then click".
- `input type=date|time|month`: the accepted ISO format, so `type` fills it without the picker. Custom calendars are grids: their day buttons carry `disabled` and `selected`.
- `input type=file`: `accept` and `multiple`.
- Submit and navigation buttons of the form, and a step indicator when one exists (`aria-current="step"`, a `progressbar`, or "Step N of M" text).

### 4.4 Diff

The diff compares the snapshot at the end of an `act` with the diff base (the end of the previous `act`; `read` steps do not move it). Entries are `+`, `-` and `~` with refs and states, in this order: new overlays and dialogs, live regions and field errors, changed controls, the rest. If the document changed or more than half of the model changed, the result is the `outline` view with `change: "outline"`, as today.

### 4.5 Wire format

One envelope for every view and for `act` results. Everything page-derived stays inside `page` ([design.md](design.md) section 3); `notes` holds fixed codes only.

```json
{
  "v": 2,
  "status": "ok",
  "session": "t_9k2",
  "snapshot": "t_9k2.3",
  "change": "outline",
  "notes": ["page_not_settled"],
  "view": "items",
  "budget": {"limit": 2000, "used": 1180},
  "more": {"args": ["--snapshot", "t_9k2.3", "--view", "items", "--page", "2"], "left": 27},
  "page": {
    "url": "https://listado.example.co/congelador",
    "title": "Congelador | Example",
    "text": "..."
  }
}
```

`page.text` is the rendered view. The grammar is line-based: two spaces of indentation per nesting level, the ref first, then the role, the quoted name and `key=value` or flag attributes. Names keep up to 200 characters and elide the **middle**, so model codes at the end survive (#24). Links print `-> href`, as a path when same-origin.

```text
# Congelador | Example  https://listado.example.co/congelador
dialog "Cookies" @2
  button "Aceptar" @3
  button "Configurar" @4
search @5
  combobox "Buscar productos" @6 value="congelador"
group "results" 48 items, showing 1-3 @20
  1. @21 "Congelador Horizontal Haceb 199 L Blanco" -> /p/MCO123 | $1.299.900 was=$1.599.900 | 4.9 (113)
  2. @24 "Congelador Challenger CH-405 Dual 300 L" -> /p/MCO456 | $1.849.000 | 4.6 (41)
  3. @27 "Congelador Electrolux EFC20 200 L" -> /p/MCO789 | $1.399.000
nav "Categorías" 36 links @8
contentinfo 52 links @9
```

```text
form "Datos personales" step=2/4 @40
  @41 textbox "Correo electrónico" required invalid="Ingresa un correo válido" value="juan@"
  @42 combobox "Ciudad" expanded value="Barr" options=@43
    @44 option "Barranquilla"
    @45 option "Barrancabermeja"
  @46 textbox "Fecha de nacimiento" type=date format=YYYY-MM-DD
  @47 button "Adjuntar hoja de vida" file accept=".pdf,.docx"
  @48 button "Continuar"
```

`--shape nodes` returns `page.nodes` (structured JSON) instead of `page.text`, for programs. The bump to `"v": 2` is needed because `page.text` replaces the `outline` array (section 9 asks the owner).

## 5. Readiness

One rule for every site:

1. **Committed**: the main document responded. If it never commits within `--timeout`, the result is `failed` with `timeout`. This is the only timeout.
2. **Ready**: `DOMContentLoaded` fired. The model can be built from here.
3. **Settle**, bounded by `min(5 s, remaining --timeout)`: network idle (WebSockets, event streams, beacons and long polls ignored) and 300 ms without mutations outside always-mutating subtrees (carousels, tickers). If the next step names a target, waiting for that target replaces the general quiet.
4. If the settle cap is hit, or `load` never fired, the result is **`ok` with `page_not_settled`** and whatever the model holds. A heavy page with endless trackers returns what loaded (#22).

5. **Never empty without a reason.** After the settle, a model with no named node and under 50 characters of visible text is not returned as `ok`. One extra settle runs (still inside `--timeout`) and the wall classifier of section 6 runs. If the model is still empty the result is `failed` with one reason: `blocked_by_site` or `captcha_required` when a wall is detected, `not_rendered` when the DOM has elements but nothing is visible yet (a client-rendered page that did not render before the budget ran out), or `empty_page` when the document itself has no content. amazon, target and temu (`ok` with an empty outline in the baseline) must end in content or one of these reasons.

`--timeout` exists on `read` and `act` (default 30 s, bounded by `step_timeout_max`). SPA route changes (`Page.navigatedWithinDocument`) count as a settle point inside the same document: refs that survive stay valid.

## 6. Browser identity and walls

**Identity.** tokk drives a real Chrome for a real user, so it presents as one:
- User agent: the real Chrome version string with the `HeadlessChrome` token replaced by `Chrome`, and matching client hints brands (`Emulation.setUserAgentOverride` with `userAgentMetadata`).
- `Accept-Language`, `--lang` and the timezone from the host user's locale settings.
- Default viewport 1280 x 800, the same as the corpus ground truth.
- No `--enable-automation`. `navigator.webdriver` is left as Chrome sets it: overriding it, faking plugins, canvas or WebGL fingerprints, solving captchas or rotating IPs is **evasion** and stays out.

**Walls.** After each settle the model is classified. All codes are fixed strings; what the wall says goes in `page`.

| Situation | Detection | Result |
|---|---|---|
| Consent or cookie banner | Overlay (fixed or modal, over 30% of the viewport or `role=dialog`) with accept or reject controls | `ok`, note `consent_wall`, overlay rendered first |
| Login wall | Overlay or main content dominated by a password field or "sign in" controls, while the URL is not a login page | `ok`, note `login_wall` |
| Captcha | reCAPTCHA, hCaptcha or Turnstile frames or challenge scripts covering main content | `failed`, reason `captcha_required`. tokk never solves it; the owner can solve it in a headed session (section 9) |
| Blocked | 403 or 429 with a challenge page, or a known bot-wall interstitial with no content | `failed`, reason `blocked_by_site` |

This turns #23's silent wall into either a dismissible overlay or a reason. Whether the three `http_403` sites and the MercadoLibre listings stop walling once the user agent is fixed is the first measurement of milestone M3.1. A 403 that survives honest defaults stays `blocked_by_site`: that is the correct answer, not a bug to evade.

## 7. `act` on the model

```mermaid
sequenceDiagram
    participant A as Agent
    participant D as Daemon
    participant M as Page model
    participant C as Chrome

    A->>D: act steps with @21 and names
    loop each step
        D->>M: resolve ref or name
        M-->>D: backendNodeId or stale_ref or ambiguous
        D->>D: classify as today, payments go to approval
        D->>C: scroll into view, actionability, Input dispatch
        D->>D: readiness settle
        C-->>M: delta from dirty subtrees
    end
    D->>M: freeze snapshot
    M-->>D: diff against the base, or outline if navigated
    D-->>A: envelope with the diff view and refs
```

- Each step result keeps the milestone 2 shape (`steps` with index, status, reason) and the final envelope carries the `diff` view.
- New steps the catalog needs: `upload` (`{"upload": ["@47", {"file": "cv.pdf"}]}`; the CLI reads the file in the agent's environment and streams it, the daemon writes it to the session directory and calls `DOM.setFileInputFiles`), `hover` (menus, T20) and `scroll` with a goal (`{"scroll": {"until": "items", "more": 20}}`, T7: scrolls until 20 new items arrive or 2 settles bring none, inside `--timeout`). `switch` and `dialog` are already in [design.md](design.md).
- **Downloads**: `Browser.setDownloadBehavior` saves into the session directory; the step returns the note `download` with name, size and MIME inside `page`; `read --mode download --id N` streams the bytes to the CLI, which writes them in the agent's environment, like `look`.
- **Tabs**: each tab has its own model and refs. A new tab or popup becomes active with the `new_tab` note; when an OAuth popup closes, the opener becomes active again with `tab_closed`.
- **Payments**: unchanged. The ref resolves to an element, then the payment classifier of [design.md](design.md) section 5 runs. The model exposes "a card field exists in any frame" cheaply, which the classifier already needs.

## 8. Costs and verification

### 8.1 Latency per operation

| Operation | Mechanism | Measured basis | Target |
|---|---|---|---|
| Navigation to ready | Commit, DCL, settle | Read wall time p50 0.5 to 5.3 s across the 8 sites, mostly the site | Never fail after DCL; settle at most 5 s |
| Model build | Page script pass | 0.37 to 25 ms for 22 to 9,179 elements | 30 ms at 10k elements, linear, cap 50k |
| Names for one view | `getPartialAXTree` per emitted node, cached | 0.12 to 0.35 ms per node; 20 nodes in 5.9 to 8.7 ms | 60 ms for 150 new names, 0 when cached |
| Name target miss | `queryAXTree` | 16 ms floor, 158 ms worst | Only on a cache miss |
| Clickable detection | Hook plus `getEventListeners` on at most 20 candidates | under 1 ms, 0.2 to 2 ms per node | 40 ms |
| Model update | Dirty subtree re-walk | O(C x depth) | 10 ms for a typical step (perf fixtures) |
| View render, page, expand | Go over a frozen snapshot | none | 5 ms, **zero navigations** |
| Whole `read` on a warm session | Render plus uncached names | sum of the above | 70 ms plus the 5 ms CLI round trip |

### 8.2 Tokens

| Case | Today (benchmark) | Target |
|---|---|---|
| HN front page | 2,183 tokens over 4 outline pages, 4 page loads | `items`: 30 stories with href and counts in about 1,200 tokens, 1 load |
| Wikipedia article | 22,025 tokens over 32 pages, 32 page loads, 2 timeouts | `outline` 1,500 with folds; `search` 800; `text` by section; 1 load |
| Any site, first answer | 60 lines, links without href | One budgeted page holds the overlay, viewport and main content |
| Against other tools | median 5.1x smaller than Playwright MCP, 3.1x smaller than agent-browser, ties agent-browser `-i` | Keep both ratios with hrefs added; `actions` at or under agent-browser `-i` |

### 8.3 How it is verified

- **Corpus** (`feat/eval-corpus`, 56 sites with ground truth from Chrome's AX tree, 174 key actions such as search box, login, cart, consent): `tokk-eval` reports **action recall**, recall over reachable sites, failing sites and **median tokens-to-find**. Baseline: 57.5%, 82.0%, 28.6% (16 of 56), 665 tokens. Each milestone of section 10 has a target against these numbers, and no milestone may lower recall or raise tokens-to-find by more than 5% relative. The corpus grows to 70 sites and adds ground truth for items (price and href on 10 listing sites) and forms (5 sites). A site that answers `ok` with zero matched entries and no reason fails the run (section 5, rule 5).
- **Benchmark** (`test/perf`): navigations per full read must be 1 (#18, asserted with a counting fixture server); latency p50 and p95 per operation of 8.1; tokens per site against Playwright MCP and agent-browser.
- **Fixtures** (`test/fixtures`, no real sites in tests): a never-finishing subresource (#22), an unlabeled input (#11), div, img and span click targets (#12), repeated cards with prices and struck prices (#13), a virtualized list, a re-rendering React list (ref rebind), a closed shadow root, a cross-origin iframe, a consent overlay, a multi-step form with validation, a download and an upload.
- **Perf fixtures** of 1k, 10k and 50k nodes: build is linear and an update after a fixed change barely grows with N ([design.md](design.md) section 10).

## 9. Coverage

### 9.1 Open issues

| Issue | Covered by | Milestone |
|---|---|---|
| #11 unlabeled inputs dropped | AX names (placeholder, title) plus the heuristic fallback (`name` attribute) when AX is empty; nameless controls still get a ref | M3.2 |
| #12 clickable div and img | Hook, `cursor:pointer` that differs from the parent, `getEventListeners` on candidates; exposed as `clickable` | M3.2 |
| #13 group repeated items | Groups in the model, `items` view, summarized groups in `outline` | M3.6 |
| #18 `--page` reloads | Snapshots, ephemeral sessions, `--snapshot` | M3.3 |
| #21 links without href | `href` on every link node and item | M3.4 |
| #22 heavy pages time out | Readiness rule of section 5 | M3.0 |
| #23 login or cookie wall | Identity defaults, wall codes and the empty-model rule | M3.1 |
| #24 truncation and glued text | AX names, 200 characters with middle elision | M3.2 |

### 9.2 Catalog tasks

| Task | Model and views | Steps | Gap |
|---|---|---|---|
| T1 prices | `items` with price, was, rating, href | `goto`, `type`, `click` | Prices rendered only as images |
| T2 job form | `forms`, `diff` | `type`, `select`, `upload` | None known |
| T3 long article | `text`, `search` | `click` | None known |
| T4 flights | `forms` (combobox popup, date format), `diff`, `items` | `type`, `click` | Drag-only range sliders |
| T5 government form | `forms`, `diff` | `type`, `upload`, download | Captcha at the end stops with a reason |
| T6 logged-in app | `items`, `diff`, refs across reads | all | Persistent login needs checkpoints (#17) |
| T7 infinite feed | `items` cursor, item log | `scroll` with a goal | None known |
| T8 table | `text` tables as rows, `extract` | `click` for table pages | Canvas-drawn grids |
| T9 SPA | Settle on route change, ref rebind, `diff` | all | None known |
| T10 frames and shadow | One model across frames, AX for closed roots | all | Frames beyond the cap of 10 |
| T11 walls | Overlay first, `consent_wall`, `login_wall` | `click` | None known |
| T12 pagination | Links with href, `items` | `click` or `goto` | None known |
| T13 downloads | `download` note | `read --mode download` | None known |
| T14 tabs and OAuth | Model per tab, `new_tab`, `tab_closed` | `switch` | None known |
| T15 canvas and maps | `opaque` node with size and label, DOM side panels | `look` for pixels | **Canvas content is out of scope** |
| T16 captcha | `captcha_required` | none | **Solving is out of scope** |
| T17 payment | `forms` with masked card fields | secret refs, approval | Unchanged from design.md |
| T18 `--jobs` | Each job renders its own view under its own budget | `--jobs` | Memory: about 330 MB per context |
| T19 find on huge page | `search` over the whole model | none | Text past the 50k-element cap |
| T20 hover menus | `diff` shows the submenu | `hover` | None known |

### 9.3 Out of scope

- Reading pixels: canvas, WebGL, maps tiles, charts drawn without DOM, text in images. `look` gives a multimodal agent the image.
- Solving captchas, fingerprint spoofing, residential proxies, hiding `navigator.webdriver`.
- Drag and drop, gestures, file pickers opened by script without an `<input type=file>`.
- Passkeys and WebAuthn, and 2FA codes the owner did not provide as secrets.
- Video and audio content.
- An LLM inside tokk: grouping, prices and main-content detection stay deterministic.

## 10. Migration

Each milestone ships alone, keeps `act` by name working, and has a measurable target against the corpus baseline of section 0 (recall 57.5% all, 82.0% reachable, 16 of 56 sites failing, 665 median tokens-to-find). Milestones are ordered by the actions they can recover: readiness first (41 actions), identity next (22), naming third (8), then cost and new capabilities.

| Milestone | Ships | Target (corpus unless noted) |
|---|---|---|
| **M3.0** readiness | Section 5 rules 1 to 4: DCL plus bounded settle, partial with `page_not_settled`, `--timeout` on `read` | Failing or partial sites from 18 to at most 6; recall (all) from 57.5% to at least 75% (ceiling 81%); the 4 sites of #22 return `ok`; endless-subresource fixture returns `page_not_settled` |
| **M3.1** identity and empty-model rule | User agent without `HeadlessChrome`, client hints, user locale; wall codes; rule 5 of section 5 | Zero sites with `ok` and an empty model; every failing site carries a wall or network reason; recall (all) at least 82%; the 2 URLs of #23 return listings or `blocked_by_site` |
| **M3.2** names and clickables | AX names for emitted nodes (cached), heuristic and `queryAXTree` fallbacks, 200 characters with middle elision; hook, `cursor:pointer` and `getEventListeners` | Recall (reachable) from 82.0% to at least 92%; `search_input` from 33.3% to at least 80%; at least 7 of the 13 `ax_missing` actions found; #11, #12 and #24 fixtures pass |
| **M3.3** snapshots | Script output frozen into a Go snapshot with an id; ephemeral sessions; `--snapshot` | Exactly 1 navigation per full read (benchmark, counting fixture server); no `partial` site caused by a later page timing out |
| **M3.4** refs and hrefs | `backendNodeId` + `loaderId` refs in `outline` and `diff`; steps accept `@N`; stale detection and rebind; `href` on links | Ref fixtures (re-render, navigation, ambiguity) pass; tokens-to-find rises at most 10% with hrefs added |
| **M3.5** budgeted outline | Priority selection, folds, `--expand`, envelope `v: 2` with `page.text` | Median tokens-to-find from 665 to at most 450; at least 90% of found actions on the first page; recall unchanged |
| **M3.6** items | Groups, `items` view, price and rating, items cursor | HN: 30 stories with href in at most 1,300 tokens and one load (benchmark); item ground truth on 10 listing sites: price and href recall at least 90% |
| **M3.7** forms and files | `forms` view, `upload`, `hover`, downloads | Forms ground truth on 5 sites: label and required recall at least 95%; multi-step form, upload and download fixtures pass |
| **M3.8** text and search | `text` view, BM25 over model text blocks, `extract` on the model | Long article fixture read by section with 1 load; `search` finds collapsed and below-the-fold content |
| **M3.9** incremental model | Dirty-subtree deltas replace the per-step rebuild; `scroll` with a goal; item log | 10k and 50k perf fixtures: update time flat in N; virtualized list fixture keeps every scrolled item |

M3.0 and M3.1 do not touch the page script, so they can ship on top of milestone 2 right away. Until M3.5 the envelope stays `v: 1` and only adds fields (`snapshot`, `ref`, `href`), so the CLI and existing tests keep working. The page script (`outline.js` on main, `tokk.js` after milestone 2) is changed in place: M3.2 to M3.4 add record fields and the delta entry point. The in-page name hashmaps used by `act` stay as the first lookup, with the AX name cache and `queryAXTree` behind them, until M3.4 moves resolution to the daemon.

## 11. Decisions for the owner

1. **Envelope `v: 2`** at M3.5: `page.text` (rendered view) replaces the `outline` array. There is no release yet, so a clean break now is cheaper than carrying both. Alternative: keep `v: 1` and add `page.text` beside the array.
2. **`upload` step in v1**: [design.md](design.md) section 3 leaves it out "unless it turns out to be needed"; T2 and T5 need it. Files are read by the CLI in the agent's environment, never by the daemon from a path.
3. **Headed hand-off**: a config switch to run the session's Chrome headed so the owner can solve a captcha or a login with 2FA, then the agent continues. Without it, T16 and part of T6 end at the reason.
4. **Ephemeral read sessions** keep a page alive for 120 s after `read <url>` (about 330 MB while alive). The alternative is a snapshot-only cache that cannot expand or search below the fold.
