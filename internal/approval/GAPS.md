# Approval state machine: gaps found in docs/design.md

Rows skipped with `t.Skip("gap: ...")` are marked SKIP. The others are assumptions the code makes where the spec is silent; each is covered by a normal test but should be confirmed.

| Rows | Kind | Gap | Code behavior |
|---|---|---|---|
| T21 | SKIP (contradiction) | The row says the dialog "closes and invalidates the context" for `open_detached` and `approved_detached`, but T18 and T23 say the dialog is already closed in `approved_detached`. | Emits `close_dialog_invalidate_auth` for both states (the table rules). Not asserted for `approved_detached`. |
| T7, T10, T55 | SKIP (gap) | "interrupted (130 or 143) if the client can print it": the status when it cannot print is not stated. | `status: none`, no exit. Not asserted. |
| T13, T20, T24, T42, T43 | SKIP (gap) | Deadlines are never said to be inclusive or exclusive. | Expired when `at >= deadline`. Only the "just before" side is asserted (`TestTickBeforeDeadlineChangesNothing`). |
| T59 vs T6 and T62 | SKIP (gap) | For `intent resolve` the order is T62, T63, T4, but an unreadable ledger (T6) is not placed in it. T62 and T63 need the ledger. | Unreadable ledger is checked first (T6). Case `unreadable_ledger_vs_T62` is skipped. |
| T26, T30 | Ambiguity | "the approval's own pending reservation does not count" in the foreign-intent check, but a `pending` reservation is by definition not an unresolved intent, so the exclusion is vacuous as written. | Any ledger entry carrying the approval's own id is ignored, in the T5 check and in the T26 re-query. |
| T65 | Ambiguity | The "after the resolution is written" branch cannot be reached through `Apply`, because T60 writes the resolution and completes in one step. | Handled when the machine is built with `IntentWritten` in a resolve `executing` state. |
| T36, T52 | Ambiguity | T36 gives `session_error` or `daemon_error` without "if any CLI is connected" (T15 and T52 have it). | T36 reports the status always; T52 only when a CLI is connected. |
| T8 | Ambiguity | "session close, Chromium or daemon crash" gives `session_error (5)` or `daemon_error (6)` without saying which event gives which. | Session close and Chromium crash: 5. Daemon crash: 6 (as in T15, T16, T36). |

Out of scope (not in the table): held-request aborts (detection by observed requests), the paused-session TTL, and the job-context closing of the paragraph under "Intent ledger" other than T42 and T58.
