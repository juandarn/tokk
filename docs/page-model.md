# Page model and views

How `tokk` understands a page well enough for **any** web task an agent might do, at a bounded cost in latency and tokens. This document replaces the per-issue fixes proposed in #11, #12, #13, #18, #21, #22, #23 and #24 with one architecture. **Approvals gate payments only** (owner decision): the delete, send and confirm rows of [design.md](design.md) section 5 are superseded. Refs and views feed the payment classification of section 7, which runs after the element is resolved.

Status: **proposal**. Only M3.0 (section 10) is implemented; long polls are requests pending over 3 s, and always-mutating subtrees are nodes rewritten more than 3 times. Measured numbers come from the eval corpus baseline committed on main (`test/corpus/RESULTS.md` and `test/corpus/results/2026-12-11-1ce42b8.json` at `5b8a682`: 55 sites, 160 actions, tokk `1ce42b8`, Chrome 158), the read benchmark (`test/perf/RESULTS.md`, branch `feat/perf-bench`, 8 sites), the page-understanding research run (same 8 sites, Chrome 158, Apple M5) and a per-node AX name measurement at 1k, 9k and 30k elements. Numbers marked **target** are goals that the corpus and the benchmark must confirm (section 8); numbers marked **unmeasured** are estimates.

## 0. Baseline: where recall is lost

The corpus misses 78 of 160 key actions (recall 51.2% over all sites, 91.1% over sites that returned a page; 25 of 55 sites failing; median tokens-to-find 665). Attributing every miss to its cause:

| Cause | Sites | Actions lost | Share of misses | Fixed by |
|---|---|---|---|---|
| Load timeout at 30 s | 21 | 57 | 73% | Readiness (section 5) |
| `http_403` (indeed, oracle, stackoverflow) | 3 | 10 | 13% | Identity (section 6) |
| `ok` with an **empty outline** (amazon, booking) | 2 | 7 | 9% | Identity and the empty-model rule (section 5) |
| `network_error` (reddit) | 1 | 3 | 4% | Not tokk's: reported as is |
| Page read, action not found (dell cookie consent) | 1 | 1 | 1% | Names and clickables (section 3.1) |

**Readiness and identity together are worth 74 of 78 misses; naming is worth 1.** That run had a slow network (first-page latency up to 29 s on sites that loaded), so part of the 57 timeouts may be the network, not tokk: **M3.0 starts by re-running the baseline** at the same commit and both runs are kept. The ground truth was taken with a user agent without `HeadlessChrome` **and** a longer wait (`load` up to 45 s, then 3 s; `test/corpus/groundtruth/main.go:255`). That shows the actions exist, but it confounds the two levers: how the 74 split between readiness and identity is unknown until the 2x2 experiment of section 5. The milestones (section 10) are ordered by this table.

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
| R17 | **Payment approval**: a ref resolves to an element, then the payment classification of section 7 runs. No model cap can hide a card field from it. |
| R18 | **Bounded cost** on huge pages and under `--jobs`. |
| R19 | **Honest limits** (canvas, captcha) return a reason, never a silent empty result. |

## 3. Architecture

```mermaid
flowchart LR
    subgraph Chrome["Chrome tab (per frame)"]
        PS["Page script in an isolated world per frame: one pass, mutation log, dirty set"]
        AX["Chrome AX tree"]
    end
    subgraph Daemon["Daemon"]
        RD["Readiness: DCL or cap, bounded settle"]
        PM["Page model: nodes, refs, groups, text blocks"]
        NC["AX name cache by backendNodeId"]
        SN[("Snapshot: one current per session")]
        VW["Modes: outline, items, text, search, forms, diff"]
        RS["Ref resolver for act"]
        CP["Card-field probe: every frame, every shadow root, uncapped"]
    end
    RD --> PS
    PS -->|"records + deltas"| PM
    AX -->|"names of the top K nodes at freeze"| NC
    NC --> PM
    PM --> SN
    SN --> VW
    VW -->|"envelope under a token budget"| CLI["CLI / MCP"]
    CLI -->|"act steps with @refs or names"| RS
    RS --> PM
    CP --> RS
    RS -->|"backendNodeId, actionability, Input.*"| Chrome
```

**The model lives in the daemon, not in the page.** Today `outline.js` (`tokk.js` after milestone 2) computes names in the page and returns a flat list per request. Moving the model to the daemon is what makes snapshots (paging without reload), refs bound to `backendNodeId` (a CDP concept), AX names (a CDP-only source) and a diff base that survives navigation possible. The page script keeps only what must run in the page: the single pass, the MutationObserver and the hooks. This supersedes "State inside the page" in [design.md](design.md) section 7: the BM25 index and the name indexes move to Go; the pass, the dirty tracking and the subtree hash stay in the page.

### 3.1 Sources and why

| Source | Gives | Cost (measured) | Use |
|---|---|---|---|
| Page script pass (isolated world) | Structure, visibility, viewport position, hrefs, form state, text blocks, `cursor:pointer`, shape signature for grouping | 0.37 ms (22 elements) to 25 ms (Wikipedia, 9,179 elements), linear | **Always**, once per document, then deltas |
| `Accessibility.getPartialAXTree` by `objectId` | Role, **accessible name**, states (checked, expanded, invalid, required), `backendDOMNodeId` | Per node, **grows with page size**: 0.23 ms at 1k elements, 0.78 ms at 9k, 2.3 ms at 30k | Names of the top K nodes when a snapshot is frozen, and of resolved targets |
| `Accessibility.queryAXTree` | Elements by accessible name and role, including closed shadow roots | 16 ms floor, 158 ms worst (Wikipedia links) | Fallback when a name target misses the model |
| `DOM.getDocument` with `pierce: true`, **per frame session** | Every shadow root, open or closed, and same-process frame documents, with `backendNodeId`. It does **not** return out-of-process frames (verified on Chrome 158) | Full pierce 108 ms at 27k elements, 350 ms at 90k | Enumerate closed shadow roots for the pass and for the card-field probe, on each frame's own session |
| `Target.setAutoAttach` (`flatten: true`), recursive | One CDP session per out-of-process frame, popup and tab | **unmeasured** | Every per-frame call of this table (isolated world, pass, AX, probe, file chooser) runs on the frame's own session |
| addEventListener hook (main world, untrusted hint) | Elements with click listeners | under 1 ms, adds 0 to 5% clickables | Candidates for R16 |
| `Accessibility.getFullAXTree` | Whole AX tree | 1 to 28 ms on mid pages, **455 ms and 7.5 MB on Wikipedia** | **Not in the hot path.** Corpus ground truth only |
| `DOMSnapshot.captureSnapshot` | Layout of every node | 0.5 to 140 ms | **Not in the hot path.** Cost grows with the page and the pass already gives what views need |

**Names come from Chrome.** AX names handle CSS-generated text, layout-aware spacing ("Blanco 4.9 (113)" instead of "Blanco4.9 (113)", #24) and never invent a name; the hand-written heuristics disagreed with the AX tree on 58 of 196 HN entries and 127 of 209 MDN entries.

**Names are fixed when a snapshot is frozen.** Because the per-node cost grows with the page (150 names cost 38 ms at 1k elements, 136 ms at 9k, 450 ms at 30k), names are not fetched per page of a view: that would make page 2 depend on what page 1 fetched and on timing. At freeze, the daemon fetches AX names for the first **K** nodes in the selection order of section 4.1 (overlays, viewport, main content, the rest) that are not already cached: K = 150 up to 10,000 elements, K = 50 above (about 115 ms at 30k, computed from the measured per-node cost; **unmeasured** above 30k). The cut is by count, never by time, so a slow Chrome does not change the output. Every other node keeps the heuristic name the pass computed, and the envelope carries the note `heuristic_names`. Every page, expand and search of that snapshot reads the same names. Cached names of unchanged nodes (by `backendNodeId`, invalidated by mutation) are reused and do not count against K. The heuristic name is also the fallback when the AX name is empty (#11). A step target always gets its AX name at resolution (one call).

### 3.2 The model

A **document model** exists per frame document, keyed by the frame's `loaderId`. Its nodes are only the elements worth naming, not the whole DOM:

| Kind | Examples | Fields |
|---|---|---|
| `landmark` | banner, navigation, main, complementary, contentinfo, search, form, region, dialog | role, name, subtree counts |
| `heading` | h1 to h6, `role=heading` | level, text |
| `control` | link, button, textbox, combobox, checkbox, radio, option, tab, menuitem, slider, file input, clickable | role, name, href, value, states, `inViewport`, `box` |
| `group` | repeated siblings (section 4.2) | shape signature, item count, item keys |
| `text` | paragraph, list item, cell, caption, pre | text (normalized), heading path |
| `table` | `<table>` and `role=grid` | header, row count |
| `opaque` | canvas, video, embed, skipped frame | size, nearest label |

Each node keeps: its in-page sequence id (WeakMap in the page script), `backendNodeId` once resolved, frame, parent, document order, a 64-bit subtree hash (the order-independent Merkle hash of [design.md](design.md) section 7) and its name with its source (AX or heuristic).

**Masking happens when records are built.** The page script writes `••••` for sensitive values ([design.md](design.md) section 3) into the record itself, so the model, every snapshot and every mode (`forms`, `diff`, `search`, `extract`) never hold the raw value.

**Lifecycle.**
- **Build**: after readiness (section 5), the page script runs the pass and returns compact records. Same-origin frames and open shadow roots are walked in the same pass. Closed shadow roots are enumerated with `DOM.getDocument` (`pierce: true`) and walked from their resolved object in the same world. The daemon auto-attaches recursively (`Target.setAutoAttach` with `flatten: true` on every new session), so each out-of-process frame has its own session; pierce on the page session never reaches them. Every frame the script cannot reach, out-of-process or same-site cross-origin in the same process, gets its own isolated world (`Page.createIsolatedWorld` on the frame's session) and its records are attached under the `iframe` node.
- **Update**: the MutationObserver marks dirty subtree roots. At the next settle the daemon asks for a delta: the script re-walks only the dirty roots, O(C x depth). AX names of changed nodes are invalidated. If more than half of the nodes changed, or the document changed (`loaderId`), the model is rebuilt.
- **Snapshot**: the model is frozen into a **snapshot** at each settle point (end of a `goto`, end of an `act`, a `read` without `--page`, `--expand` or `--snapshot`). A `read` with any of those three renders the current snapshot and **never freezes**. Modes always render a snapshot, never the live page, so every page of a mode comes from the same state. A session holds **one** current snapshot, which the next freeze replaces, plus the diff base.

**Bounds for huge pages.**
- The pass stops at 50,000 elements (about 140 ms by the measured slope, **unmeasured**) and returns a partial model with the `partial_model` note. Nodes are recorded in document order; what was not walked is reachable through `search` only after a scroll or expand re-walk.
- Text blocks are capped at 2 MB per document.
- Frames: at most 10 frames per tab are modeled; frames under 50 x 50 px or invisible are skipped (ads and trackers) and stay as `opaque` nodes. **A frame with any input, select, textarea or contenteditable is never skipped and does not count against the cap.**
- Names: K per freeze (section 3.1), so name time per freeze is bounded by K, not by the view.

### 3.3 Refs

A ref is `@` plus a number from **one counter per session**, shared by all its tabs and never reused: `@12`. The daemon keeps `@12 -> {tab, frame, loaderId, backendNodeId, role, name, nameSource, itemKey, stable}`. `nameSource` is `ax` or `heuristic` (section 3.1), and names are only compared with a name of the same source. `itemKey` is the item key (section 4.2) when the element belongs to an item. `stable` holds the element's `id`, `name` and `href` attributes when present.

- **Stable within a document**: a node keeps its number across reads, diffs and updates, because the number is keyed by `backendNodeId`. The agent can read once and act several times.
- **Shared by `read` and `act`**: every mode prints refs; every step accepts a ref where it accepts a name (`{"click": "@12"}`, `{"type": ["@14", "Juan"]}`). Names keep working (`{"click": "Search"}`): they resolve through the model first, and on a miss through `queryAXTree`.
- **Resolution** (also covers payments: the resolved element goes to the payment classification of section 7):

```mermaid
flowchart TD
    R["Step names @12"] --> T{"Is the ref's tab the active tab?"}
    T -->|No| ST0["failed: stale_ref"]
    T -->|Yes| D{"Same loaderId as the ref?"}
    D -->|No, navigated| ST["failed: stale_ref, page.closest lists candidates on the new page"]
    D -->|Yes| A{"backendNodeId still attached?"}
    A -->|Yes| F{"Role and same-source name still match?"}
    F -->|Yes| ACT["Actionability, classify, dispatch"]
    F -->|"No, the element changed"| ST2["failed: stale_ref with the new name"]
    A -->|"No, re-rendered"| RB{"Exactly one attached node with this role and same-source name, and the same item key or a matching id, name or href?"}
    RB -->|Yes| NOTE["Rebind with note ref_rebound"] --> ACT
    RB -->|No| ST3["failed: stale_ref with candidates"]
```

A ref never crosses a navigation or a tab switch: if the document or the tab changed, the agent's view of the page is outdated and acting on a guess is how wrong purchases happen. Within the document, a re-rendered element (React, Vue) is rebound only through its item key or a matching stable attribute (`id`, `name`, `href`), and only when one node matches; otherwise `stale_ref`. Role and name alone never rebind and position is never used, so two identical "Add to cart" buttons rebind only through their item key. Session checkpoints (#17) log each executed step with the resolved role, name, name source and item key, **never the ref**: a ref means nothing after a restart. Elements in **closed shadow roots** become actionable: the AX tree and `DOM.getDocument` with `pierce` reach them and return a `backendNodeId`, so `DOM.getBoxModel` and `Input.*` work as for any element **(verify)**, which lifts the v1 limit "read but not act".

## 4. Views

A view is a projection of one snapshot under a **token budget**, selected with `--mode`. Tokens are estimated as bytes / 4 of the rendered text, the same estimator as the benchmark, so the budget is deterministic and testable.

| Mode | Returns | Default budget | Replaces |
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
- `read --session <id> --mode <m> --page N` serves page N of a deterministic partition of the session's current snapshot and never navigates. Paging, expand and search need a session: there is no snapshot without one.
- Every truncated envelope carries `more` with the exact arguments for the next call, including `--snapshot <id>` as a guard: if the session froze a newer snapshot since, the read fails with `session_error` reason `snapshot_expired` instead of mixing two states.

### 4.2 Items

A **group** is a run of at least 3 siblings (or cousins in the same grid) with the same **shape signature**: the tag and role sequence of the first 3 levels, ignoring classes and text. `li`, `article`, `tr` and repeated `div` cards all qualify. Nested groups keep the outermost that has links.

For each item, deterministic fields:
- **Primary link**: the heading link, else the link with the longest name, with its href.
- **Title**: the primary link's name, else the first heading.
- **Price**: `itemprop=price` or a matching JSON-LD `Offer` first; else text matching a currency symbol or ISO code next to a number, parsed with the **site's** locale (`<html lang>`, else `og:locale`), never the user's: `$1.299.900` is 1299900 on a Colombian site. Struck-through amounts (`<del>`, `<s>`, `line-through`) become `was`.
- **Rating**: `itemprop=ratingValue`, `aria-label` such as "4.9 out of 5", or a number followed by a count in parentheses.
- **Short text**: the remaining visible text, 120 characters.
- **Actions**: refs of the item's other controls (add to cart, upvote, comments).

Items are keyed by **content**: the primary link's href, else the title, within the group's shape signature. Never by `backendNodeId`, which a re-render or a virtualized list changes. On **infinite scroll** new items append to the group and an items cursor continues after the last item returned. Items that a **virtualized list** removes from the DOM stay in a per-session item log (at most 1,000 per group), so the agent can still list what it scrolled past.

### 4.3 Forms

For each `<form>`, or each cluster of fields without one:
- Fields in order with ref, role, name (label), type, value, `required`, `invalid` with the message (`validationMessage`, `aria-errormessage` or `aria-describedby` text), `disabled`, `readonly`. Sensitive values are already `••••` in the record (section 3.2).
- `select`: the selected option, the first 10 options and the count. `combobox`: `expanded`, and when open, the ref of the popup listbox and its first options, so autocomplete is "type, then read the options in the diff, then click".
- `input type=date|time|month`: the accepted ISO format, so `type` fills it without the picker. Custom calendars are grids: their day buttons carry `disabled` and `selected`.
- `input type=file`, and the button that opens it when the input is hidden: `accept` and `multiple`.
- Submit and navigation buttons of the form, and a step indicator when one exists (`aria-current="step"`, a `progressbar`, or "Step N of M" text).

### 4.4 Diff

The diff compares the snapshot at the end of an `act` with the diff base (the end of the previous `act`; `read` steps do not move it). Entries are `+`, `-` and `~` with refs and states, in this order: new overlays and dialogs, live regions and field errors, changed controls, the rest. If the document changed or more than half of the model changed, the result is the `outline` view with `change: "outline"`, as today.

### 4.5 Wire format

One envelope for every mode and for `act` results. Everything page-derived stays inside `page` ([design.md](design.md) section 3); `notes` holds fixed codes only.

```json
{
  "v": 2,
  "status": "ok",
  "session": "s_9k2",
  "snapshot": "s_9k2.3",
  "change": "outline",
  "notes": ["page_not_settled"],
  "mode": "items",
  "budget": {"limit": 2000, "used": 1180},
  "more": {"args": ["--session", "s_9k2", "--snapshot", "s_9k2.3", "--mode", "items", "--page", "2"], "left": 27},
  "page": {
    "url": "https://listado.example.co/congelador",
    "title": "Congelador | Example",
    "text": "..."
  }
}
```

`page.text` is the rendered view. The grammar is line-based: two spaces of indentation per nesting level, the ref first, then the role, the name and `key=value` or flag attributes. **Every string that comes from the page** (names, values, hrefs, text blocks, prices, origins) is printed as a JSON string literal: quotes, backslashes and control characters are escaped, so the page can never inject a raw newline, a fake line or a fake attribute. Inside those strings, a literal `@` followed by a digit is printed as the six characters `\u0040`, so `@<digit>` in the output is always a ref. Elements of a cross-origin frame are indented under a `frame "<origin>"` line, so the agent sees which origin it acts on. Names keep up to 200 characters and elide the **middle**, so model codes at the end survive (#24). Links print `-> "href"`, as a path when same-origin.

```text
# "Congelador | Example"  "https://listado.example.co/congelador"
dialog "Cookies" @2
  button "Aceptar" @3
  button "Configurar" @4
search @5
  combobox "Buscar productos" @6 value="congelador"
group "results" 48 items, showing 1-3 @20
  1. @21 "Congelador Horizontal Haceb 199 L Blanco" -> "/p/MCO123" price="$1.299.900" was="$1.599.900" rating="4.9 (113)"
  2. @24 "Congelador Challenger CH-405 Dual 300 L" -> "/p/MCO456" price="$1.849.000" rating="4.6 (41)"
  3. @27 "Congelador Electrolux EFC20 200 L" -> "/p/MCO789" price="$1.399.000"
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

The bump to `"v": 2` is needed because `page.text` replaces the `outline` array (section 11 asks the owner).

## 5. Readiness

One rule for every site:

1. **Committed**: the main document responded. If it never commits within `--timeout`, the result is `failed` with `timeout`. This is the only timeout.
2. **Ready**: `DOMContentLoaded` fired, or 5 s passed since commit, **whichever comes first**. A page whose DCL is late (a blocking script, a streamed document) is built from the partial DOM it has.
3. **Settle**, bounded by `min(5 s from ready, remaining --timeout)`: network idle (WebSockets, event streams, beacons and long polls ignored) and 300 ms without mutations outside always-mutating subtrees (carousels, tickers). If the next step names a target, waiting for that target replaces the general quiet.
4. If ready came from the cap, the settle cap is hit, or `load` never fired, the result is **`ok` with `page_not_settled`** and whatever the model holds. A heavy page with endless trackers returns what loaded (#22).
5. **Never empty without a reason.** After the settle, a model with no named node and under 50 characters of visible text is not returned as `ok`. One extra settle runs (still inside `--timeout`) and the wall classifier of section 6 runs. If the model is still empty the result is `failed` with one reason: `blocked_by_site` or `captcha_required` when a wall is detected, `not_rendered` when the DOM has elements but nothing is visible yet (a client-rendered page that did not render before the budget ran out), `empty_page` when the document itself has no content, or `no_outline` when there is visible text but the outline has no entry at all. Implemented in M3.0 except the wall reasons (M3.1). amazon, target and temu (`ok` with an empty outline in the baseline) must end in content or one of these reasons.

`--timeout` exists on `read` and `act` (default 30 s, bounded by `step_timeout_max`). SPA route changes (`Page.navigatedWithinDocument`) count as a settle point inside the same document: refs that survive stay valid. The 5 s caps are initial values, set by the experiment below.

**Measure before targeting.** The corpus logs commit, DCL and `load` times per site. Before the M3.0 and M3.1 targets are fixed, it runs a 2x2 experiment: wait (this rule vs. the ground truth's `load` up to 45 s plus 3 s) x user agent (today's `HeadlessChrome` vs. section 6). The four recall numbers split the 74 actions of section 0 between readiness and identity, and the targets of section 10 come from them.

## 6. Browser identity and walls

**Identity.** tokk drives a real Chrome for a real user, so it presents as one:
- **Launch flags are owned by this design** (a separate code fix is in progress): `--remote-debugging-pipe`, site isolation left on, no `--disable-popup-blocking`, no `--enable-automation`.
- User agent: the real Chrome version string with the `HeadlessChrome` token replaced by `Chrome`, and matching client hints brands (`Emulation.setUserAgentOverride` with `userAgentMetadata`), applied to **every new target before it resumes**: tabs and popups are auto-attached paused at **browser level**, OOPIFs recursively per session (`Target.setAutoAttach` with `waitForDebuggerOnStart` and `flatten`), get the override, then run. The resume (`Runtime.runIfWaitingForDebugger`) is issued by the daemon's target handler, outside the step's await, so a click that opens a popup cannot deadlock waiting on a target that waits on it. A popup's first request never carries `HeadlessChrome`.
- Profile preference `plugins.always_open_pdf_externally: true`, so a PDF opened inline downloads (section 7) instead of rendering in the viewer.
- `Accept-Language`, `--lang` and the timezone from the host user's locale settings. The corpus pins one locale and timezone for every run and records them in `RESULTS.md`.
- Default viewport 1280 x 800, the same as the corpus ground truth.
- `navigator.webdriver` is left as Chrome sets it: overriding it, faking plugins, canvas or WebGL fingerprints, solving captchas or rotating IPs is **evasion** and stays out.
- `WebAuthn.enable` with no authenticator in every tokk Chrome, so no page can raise an OS Touch ID sheet: the only Touch ID prompt tokk shows is the daemon's payment approval.

**Walls.** After each settle the model is classified. All codes are fixed strings; what the wall says goes in `page`.

| Situation | Detection | Result |
|---|---|---|
| Consent or cookie banner | Overlay (fixed or modal, over 30% of the viewport or `role=dialog`) with accept or reject controls | `ok`, note `consent_wall`, overlay rendered first |
| Login wall | Overlay or main content dominated by a password field or "sign in" controls, while the URL is not a login page | `ok`, note `login_wall` |
| Captcha | reCAPTCHA, hCaptcha or Turnstile frames or challenge scripts covering main content | `failed`, reason `captcha_required`. tokk never solves it; the owner can, through the headed hand-off |
| Blocked | 403 or 429 with a challenge page, or a known bot-wall interstitial with no content | `failed`, reason `blocked_by_site` |

**Implemented for `goto` (read, `read -s <url>` and act):** a navigation that ends on a wall is `failed` with reason `wall` and `kind` (`captcha`, `login`, `verification`, `blocked`), the final URL (`url` on a read, `page.url` on an act) and a fixed message that says what happened and what to do. Signals, none per site: status 403 or 429 (`blocked`); the final host or path differs from the requested one and the final path holds a challenge word (`captcha`, `challenge`, `verify`, `verification`, `blocked`, `forbidden`, `access-denied`, `login`, `sign-in`); a page under 600 characters of text with a challenge title ("Just a moment", "Access denied"...) or a captcha widget (reCAPTCHA, hCaptcha, Turnstile); a redirect that ends on a page with a password field (`login`) or a one-time-code field (`verification`). Asking for a sign-in or verification URL yourself is never a wall. The overlay login wall and `consent_wall` notes below are not implemented yet.

This turns #23's silent wall into either a dismissible overlay or a reason. Whether the three `http_403` sites and the MercadoLibre listings stop walling once the user agent is fixed is measured by the 2x2 of section 5. A 403 that survives honest defaults stays `blocked_by_site`: that is the correct answer, not a bug to evade.

**Headed hand-off, as built (M3.10, first cut).** `tokk handoff -s SESSION` opens a visible Chrome with a profile of its own, loaded with the session's cookies at the session's URL; `tokk handoff done -s SESSION` reads the window's final URL and cookies, closes the window and deletes its profile, copies the cookies into the session and loads that URL (a wall that is still up is reported as `wall`); `tokk handoff cancel -s SESSION` closes it and changes nothing. While a window is open, `read` and `act` on the session are `busy` with reason `handoff`, and the idle TTL does not close the session. The window keeps Chrome's own honest identity. **Not built yet:** the daemon-owned banner, localStorage and sessionStorage copy (cookies only), a done signal from the window itself (the owner or the agent runs `done`), and the owner-only guard (any local process that can reach the socket can run `done`).

**Headed hand-off** (approved). The owner can take over a session to solve a captcha or a login with 2FA:
- The daemon opens a **separate headed Chrome** loaded with the session's storage; the headless session is paused.
- While the hand-off is open, every `act` and `read` on the session fails with `busy` reason `handoff`: the agent neither acts nor reads anything the owner types.
- A banner owned by the daemon (a native window, not page content) says the agent is paused; a page cannot draw or hide it.
- WebAuthn stays disabled as above, so a page in the hand-off cannot fake tokk's Touch ID prompt. Passkey logins therefore stay out of scope.
- When the owner ends it, the storage is copied back, the headed browser and its profile are deleted, and the session loads the headed window's **final URL**: refs issued before are stale.
- A captcha inside a form: the owner completes **and submits** the form in the headed window (a solved captcha token is bound to that page, so it cannot be carried back), and the session resumes at the resulting URL. Lost: the headless page's in-memory state (unsaved inputs, JS state, sessionStorage not in the copied storage), the diff base, and the steps the agent had queued after the captcha, which it must send again. A payment submitted in the headed window is the owner's own act, outside tokk's approval and ledger. Masking (section 3.2) applies to everything the session records afterwards.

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
        D->>C: card-field probe
        D->>D: classify, payments go to approval
        D->>C: scroll into view, actionability, Input dispatch
        D->>D: readiness settle
        C-->>M: delta from dirty subtrees
    end
    D->>M: freeze snapshot
    M-->>D: diff against the base, or outline if navigated
    D-->>A: envelope with the diff view and refs
```

- Each step result keeps the milestone 2 shape (`steps` with index, status, reason) and the final envelope carries the `diff` view.
- New steps the catalog needs:
  - `upload` (`{"upload": ["@47", {"file": "cv.pdf"}]}`): the CLI reads the file in the agent's environment, enforces a per-file size cap (config, default 25 MB) and streams it. The daemon enforces the same cap on the bytes it receives and writes the file under a directory it generates inside the session directory, with a sanitized basename (no path separators, no leading dot, control characters dropped). With `Page.setInterceptFileChooserDialog` on (on the target frame's session), clicking the target opens no OS dialog: the daemon gets `Page.fileChooserOpened` with the input's `backendNodeId`, so a hidden input behind a styled button works, and answers with `DOM.setFileInputFiles`. If the target is the input itself, the files are set directly.
  - `hover` (menus, T20).
  - `back` (`{"back": true}`, T1): history back. It is a navigation: refs issued before it are stale, even when the back/forward cache restores the page.
  - `scroll` with a goal (`{"scroll": {"until": "items", "more": 20}}`, T7: scrolls until 20 new items arrive or 2 settles bring none, inside `--timeout`).
  - `switch` and `dialog` are already in [design.md](design.md).
- **Downloads**: `Browser.setDownloadBehavior` with `allowAndName` into the session directory, so Chrome names each file by its GUID. A PDF opened inline downloads the same way (section 6). The page's suggested filename is reported (JSON-escaped) and **never used as a path**. Only downloads that begin while a step runs are kept; any other is cancelled (`Browser.cancelDownload`) with the note `download_blocked`, as is one past the per-session caps (config, default 100 MB per file and 20 files). The step returns the note `download` with id, name, size and MIME inside `page`; `read --mode download --id N` streams the bytes to the CLI, which writes them in the agent's environment, like `look`. Downloads are deleted when the session closes.
- **Tabs**: each tab has its own model; refs come from the session counter (section 3.3) and are stale when their tab is not active. A new tab or popup becomes active with the `new_tab` note; when an OAuth popup closes, the opener becomes active again with `tab_closed`.
- **Payments: the one rule.** Approvals gate payments only. A step is a payment when its resolved target, of **any actionable kind** (button, link, `clickable`, submit), or an Enter press, meets one of:
  1. **Payment name**: its AX name **or** its heuristic name contains, as whole words, case- and accent-insensitive, one of: `pagar`, `pagar ahora`, `paga`, `comprar`, `comprar ahora`, `finalizar compra`, `realizar pedido`, `hacer pedido`, `confirmar pedido`, `confirmar pago`, `confirmar compra`, `suscribirse`, `donar`, `pay`, `pay now`, `buy`, `buy now`, `place order`, `complete order`, `complete purchase`, `confirm order`, `confirm payment`, `confirm purchase`, `subscribe`, `donate`. **Exception:** a name does not gate a plain navigation link (an `<a>` with an `http(s)` `href` that is not empty, `#...` or `javascript:`, without `role=button` or an inline `onclick`), so a store's "Buy" link to a product page runs. Such a link with a payment name is still gated inside a payment region. Likewise a `checkbox`, `radio` or `switch` (by role or `<input type>`) is never gated by name: it only flips its own state, so a "Subscribe" newsletter checkbox runs; the region rule still applies to it.
  2. **Payment region**: it is the submit of a payment region, or an Enter press inside one. The region is the target's `<form>`, else its nearest `dialog`, landmark or frame. It is a payment region when it holds a card field (including one inside a frame whose `iframe` element is in the region), a saved payment method (a selectable card, wallet or "•••• 1234" entry) or an order total (a "Total" label next to a currency amount). In a region without a `<form>`, every button or clickable in it counts as its submit; links with an `href` do not, except a link with a payment name. Other controls in the tab (edit address, change quantity) are not gated. Reservations are not gated (owner decision): `reservar`, `book now`, `checkout` and `ordenar` ("sort") are deliberately not payment names. Accepting a `confirm`, `beforeunload` or `prompt` dialog needs approval only when the step that raised it was a payment.
  - **Request holding** ([design.md](design.md) section 5) applies only to requests to known payment-provider origins, or to same-site non-GET requests sent during a step inside a payment region. A non-GET form alone is not a payment, and there is no "when in doubt" rule; the agent can still mark a step `"irreversible": true`.
  - **The probe** finding card fields, saved methods and totals is independent of the model: it runs on **every frame session** (recursive auto-attach, section 3.2) with no frame cap, no size skip and no element cap, through every shadow root, open or closed (`DOM.getDocument` with `pierce: true`). Its result is cached per frame and invalidated by **any** mutation in that frame since the last probe and by `Page.navigatedWithinDocument`, because saved-card text and totals appear without new inputs (a full pierce costs 108 ms at 27k elements, 350 ms at 90k). **It fails closed**: an out-of-process frame without a session, or a probe call that fails, makes the step a payment. Model caps (50k elements, 10 frames, K names) never hide a card field from it.

## 8. Costs and verification

### 8.1 Latency per operation

| Operation | Mechanism | Measured basis | Target |
|---|---|---|---|
| Navigation to ready | Commit, then DCL or the 5 s cap, then settle | Read wall time p50 0.5 to 5.3 s across the 8 sites, mostly the site | Never fail after commit; ready at most 5 s after commit, settle at most 5 s more |
| Model build | Page script pass | 0.37 to 25 ms for 22 to 9,179 elements | 30 ms at 10k elements, linear, cap 50k (**unmeasured** past 9k) |
| Names at freeze | `getPartialAXTree` for K uncached nodes | 150 names: 38 ms at 1k elements, 136 ms at 9k, 450 ms at 30k | At most about 140 ms up to 10k (K = 150), about 115 ms at 30k (K = 50, computed); 0 when cached |
| Name target miss | `queryAXTree` | 16 ms floor, 158 ms worst | Only on a model miss |
| Clickable detection | Hook plus `cursor:pointer` in the pass | under 1 ms | Inside the build |
| Card-field probe | Full pierce on every frame session, cached per frame, invalidated by any mutation in the frame or a same-document navigation | Full pierce 108 ms at 27k elements, 350 ms at 90k | 0 when cached; cache hit rate reported per site by the benchmark |
| Model update | Dirty subtree re-walk | O(C x depth) | 10 ms for a typical step (perf fixtures, **unmeasured**) |
| View render, page, expand | Go over a frozen snapshot | none | 5 ms (**unmeasured**), **zero navigations** |
| Whole `read` on a warm session | Render plus names of nodes changed since the last freeze | sum of the above | Under 150 ms up to 10k elements plus the 5 ms CLI round trip (**unmeasured** end to end) |

### 8.2 Tokens

| Case | Today (benchmark) | Target |
|---|---|---|
| HN front page | 2,183 tokens over 4 outline pages, 4 page loads | `items`: 30 stories with href and counts in about 1,200 tokens, 1 load |
| Wikipedia article | 22,025 tokens over 32 pages, 32 page loads, 2 timeouts | `outline` 1,500 with folds; `search` 800; `text` by section; 1 load |
| Any site, first answer | 60 lines, links without href | One budgeted page holds the overlay, viewport and main content |
| Against other tools | median 5.1x smaller than Playwright MCP, 3.1x smaller than agent-browser, ties agent-browser `-i` | Keep both ratios with hrefs added; `actions` at or under agent-browser `-i` |

### 8.3 How it is verified

- **Corpus** (main at `5b8a682`, 55 sites with ground truth from Chrome's AX tree, 160 key actions such as search box, login, cart, consent): `tokk-eval` reports **action recall**, recall over reachable sites, failing sites and **median tokens-to-find**. Baseline: 51.2% (82 of 160), 91.1% (82 of 90), 45.5% failing (25 of 55), 665 tokens; `search_input` 43.5% (10 of 23). M3.0 first re-runs it (section 0).
  - **Fixed action set**: every milestone target is measured on the same 55 URLs and 160 actions, with the pinned locale and the 1280 x 800 viewport. The corpus grows to 70 sites and adds ground truth for items (price and href on 10 listing sites) and forms (5 sites); those are reported separately and never mixed into the baseline numbers.
  - **No regressions** are gated on **all-site recall** over the fixed action set (reachable recall changes with which sites load, so it is reported, never gated): no milestone may lower it, or raise tokens-to-find by more than 5% relative. The one exception is M3.4, which may raise tokens-to-find 10% for the hrefs it adds.
  - **Tokens-to-find** today counts the cumulative tokens of every page read up to the one that holds the action, so a single 1,500-token first page already exceeds the 665 baseline. From M3.5 the harness counts tokens up to and including the matching line, reads the v2 envelope (`page.text`) and re-baselines on M3.4 output before the M3.5 target applies.
  - **Ceiling for names**: on the 30 sites reachable at baseline (90 actions), 8 are missed: 7 on the two empty-outline sites (an M3.1 problem) and 1 naming miss (dell cookie consent). Names alone can therefore reach at most 83 of 90; `search_input` there is already 10 of 11, and its all-site 43.5% is a readiness problem, not a naming one.
  - A site that answers `ok` with zero matched entries and no reason fails the run (section 5, rule 5).
- **Benchmark** (`test/perf`): navigations per full read in a session must be 1 (#18, asserted with a counting fixture server); latency p50 and p95 per operation of 8.1; tokens per site against Playwright MCP and agent-browser.
- **Fixtures** (`test/fixtures`, no real sites in tests): a never-finishing subresource (#22), a late DCL, an unlabeled input (#11), div, img and span click targets (#12), repeated cards with prices and struck prices (#13), a virtualized list, a re-rendering React list (ref rebind) with two identical buttons (no rebind without the item key), a closed shadow root, a truly cross-site iframe (page on `localhost`, frame on `127.0.0.1`, site isolation on, so it is out of process), a card field inside a closed shadow root in such a frame, a saved payment method and an order total in a form without card fields, a popup opened by a click, page text with quotes, newlines and `@12`, a consent overlay, a multi-step form with validation, a hidden file input behind a button, a download inside a step and one outside a step.
- **Perf fixtures** of 1k, 10k and 50k nodes: build is linear and an update after a fixed change barely grows with N ([design.md](design.md) section 10).

## 9. Coverage

### 9.1 Open issues

| Issue | Covered by | Milestone |
|---|---|---|
| #11 unlabeled inputs dropped | AX names (placeholder, title) plus the heuristic fallback (`name` attribute) when AX is empty; nameless controls still get a ref | M3.2 |
| #12 clickable div and img | Hook and `cursor:pointer` that differs from the parent; exposed as `clickable` | M3.2 |
| #13 group repeated items | Groups in the model, `items` view, summarized groups in `outline` | M3.6 |
| #18 `--page` reloads | One current snapshot per session, `--snapshot` guard | M3.3 |
| #21 links without href | `href` on every link node and item | M3.4 |
| #22 heavy pages time out | Readiness rule of section 5 | M3.0 |
| #23 login or cookie wall | Identity defaults, wall codes and the empty-model rule | M3.1 |
| #24 truncation and glued text | AX names, 200 characters with middle elision | M3.2 |

### 9.2 Catalog tasks

| Task | Model and views | Steps | Gap |
|---|---|---|---|
| T1 prices | `items` with price (site locale), was, rating, href | `goto`, `type`, `click`, `back` | Prices rendered only as images |
| T2 job form | `forms`, `diff` | `type`, `select`, `upload` | None known |
| T3 long article | `text`, `search` | `click` | None known |
| T4 flights | `forms` (combobox popup, date format), `diff`, `items` | `type`, `click` | Drag-only range sliders |
| T5 government form | `forms`, `diff` | `type`, `upload`, download | Captcha at the end needs the headed hand-off |
| T6 logged-in app | `items`, `diff`, refs across reads | all | Persistent login needs checkpoints (#17); 2FA through the headed hand-off |
| T7 infinite feed | `items` cursor, item log | `scroll` with a goal | None known |
| T8 table | `text` tables as rows, `extract` | `click` for table pages | Canvas-drawn grids |
| T9 SPA | Settle on route change, ref rebind, `diff` | all | None known |
| T10 frames and shadow | One model across frames, pierce for closed roots | all | Input-free frames beyond the cap of 10 |
| T11 walls | Overlay first, `consent_wall`, `login_wall` | `click` | None known |
| T12 pagination | Links with href, `items` | `click` or `goto` | None known |
| T13 downloads | `download` note | `read --mode download` | Downloads started outside a step are blocked |
| T14 tabs and OAuth | Model per tab, `new_tab`, `tab_closed` | `switch` | None known |
| T15 canvas and maps | `opaque` node with size and label, DOM side panels | `look` for pixels | **Canvas content is out of scope** |
| T16 captcha | `captcha_required` | headed hand-off | **Solving by tokk is out of scope** |
| T17 payment | `forms` with masked card fields | secret refs, approval | None known |
| T18 `--jobs` | Each job renders its own view under its own budget | `--jobs` | Memory: about 330 MB per context |
| T19 find on huge page | `search` over the whole model | none | Text past the 50k-element cap |
| T20 hover menus | `diff` shows the submenu | `hover` | None known |

### 9.3 Out of scope

- Reading pixels: canvas, WebGL, maps tiles, charts drawn without DOM, text in images. `look` gives a multimodal agent the image.
- Solving captchas, fingerprint spoofing, residential proxies, hiding `navigator.webdriver`.
- Drag and drop, gestures, File System Access pickers (`showOpenFilePicker`) that use no `<input type=file>`.
- Passkeys and WebAuthn (disabled in every tokk Chrome, section 6), and 2FA codes the owner did not provide as secrets or enter in a hand-off.
- Video and audio content.
- An LLM inside tokk: grouping, prices and main-content detection stay deterministic.

## 10. Migration

Each milestone ships alone, keeps `act` by name working, and has a measurable target on the fixed action set of section 8.3 (baseline at `5b8a682`: recall 51.2% all, 91.1% reachable, 25 of 55 sites failing, 665 median tokens-to-find). Milestones are ordered by the actions they can recover: readiness and identity first (74 actions together, split by the 2x2), naming next (1), then cost and new capabilities.

| Milestone | Ships | Target (corpus unless noted) |
|---|---|---|
| **M3.0** readiness | Section 5 rules 1 to 4: ready at DCL or the cap, partial DOM, bounded settle, `page_not_settled`, `--timeout` on `read`; re-run of the baseline; commit, DCL and load logged by the corpus; the 2x2 experiment | Fixed from the re-run and the 2x2 before work starts. Provisional: failing sites from 25 to at most 8; all-site recall from 51.2% to at least 70% (86.9% if every timed-out action is recovered); the 4 sites of #22 return `ok`; late-DCL and endless-subresource fixtures return `page_not_settled` |
| **M3.1** identity and empty-model rule | Launch flags, user agent on every target, client hints, user locale; a page-script probe for visible text and overlays; wall codes; rule 5 of section 5 | Fixed from the 2x2. Provisional: zero sites with `ok` and an empty model; every failing site carries a wall or network reason; the 2 URLs of #23 return listings or a wall code (`consent_wall`, `login_wall`, `captcha_required`, `blocked_by_site`) |
| **M3.2** names, clickables and the payment probe | AX names for K nodes at freeze, heuristic and `queryAXTree` fallbacks, 200 characters with middle elision; hook and `cursor:pointer`; card-field probe and payment names matched on both names, before any new kind becomes actionable | On the 90 actions of the 30 sites reachable at baseline: the dell consent action found, so recall excluding the two empty-outline sites goes from 82 of 83 to 83 of 83, and no action of that set lost; #11, #12 and #24 fixtures pass; the card-field, saved-method, total and out-of-process frame fixtures ask for approval |
| **M3.3** snapshots | Script output frozen into one Go snapshot per session; `--snapshot` guard | Exactly 1 navigation per full read in a session (benchmark, counting fixture server); no `partial` site caused by a later page timing out |
| **M3.4** refs and hrefs | Session-wide refs with `loaderId`, tab, name source, item key and stable attributes; steps accept `@N`; stale detection and rebind only through the item key or a stable attribute; checkpoints log role, name, name source and item key; `href` on links | Ref fixtures (re-render, identical buttons, navigation, inactive tab) pass; tokens-to-find rises at most 10% with hrefs added |
| **M3.5** budgeted outline | Priority selection, folds, `--expand`, envelope `v: 2` with `page.text` and the escaping of section 4.5; `tokk-eval` reads `page.text` and counts tokens to the matching line | Median tokens-to-find at least 30% below the M3.4 re-baseline; at least 90% of found actions on the first page; recall unchanged; the escaping fixture passes |
| **M3.6** items | Groups, `items` view, price in the site locale and rating, content keys, items cursor | HN: 30 stories with href in at most 1,300 tokens and one load (benchmark); item ground truth on 10 listing sites: price and href recall at least 90% |
| **M3.7** forms and files | `forms` view, `upload` through file-chooser interception, `hover`, `back`, downloads with caps | Forms ground truth on 5 sites: label and required recall at least 95%; multi-step form, hidden-input upload and both download fixtures pass |
| **M3.8** text and search | `text` view, BM25 over model text blocks, `extract` on the model | Long article fixture read by section with 1 load; `search` finds collapsed and below-the-fold content |
| **M3.9** incremental model | Dirty-subtree deltas replace the per-step rebuild; `scroll` with a goal; item log | 10k and 50k perf fixtures: update time flat in N; virtualized list fixture keeps every scrolled item |
| **M3.10** headed hand-off | Separate headed Chrome, frozen agent input and reads, daemon banner, storage copied back | A captcha fixture solved by hand resumes the session; `act` and `read` during the hand-off return `busy` with `handoff` |

M3.0 does not touch the page script, so it can ship on top of milestone 2 right away. M3.1 adds a probe to the page script for the empty-model rule and the walls. Until M3.5 the envelope stays `v: 1` and only adds fields (`snapshot`, `ref`, `href`), so the CLI and existing tests keep working. The page script (`outline.js` on main, `tokk.js` after milestone 2) is changed in place: M3.1 to M3.4 add record fields and the delta entry point. The in-page name hashmaps used by `act` stay as the first lookup, with the AX names and `queryAXTree` behind them, until M3.4 moves resolution to the daemon.

## 11. Decisions for the owner

1. **Envelope `v: 2`** at M3.5: `page.text` (rendered view) replaces the `outline` array. There is no release yet, so a clean break now is cheaper than carrying both. Alternative: keep `v: 1` and add `page.text` beside the array.

Already decided: `upload` is in v1 (supersedes [design.md](design.md) section 3); the headed hand-off is approved; approvals gate payments only; a session holds one current snapshot (no ephemeral sessions or snapshot cache).
