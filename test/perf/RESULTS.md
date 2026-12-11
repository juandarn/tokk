# tokk read benchmark

Run 2026-12-10 at commit `2bcfaf5`.

## Reproduce

```sh
go run ./test/perf/cmd/tokk-bench -warm 10 -rounds 3
```

## Machine

- Chip: Apple M5
- macOS: 26.5
- Chrome: Google Chrome 158.0.8127.109
- Go: go1.26.5
- CPUs: 10, memory: 16 GB
- Network: uncontrolled public internet from the host machine: no throttling, no pinned DNS or CDN edge, other apps share the link. Absolute latency varies run to run; compare ratios.

## Latency

Client wall time of one `tokk read --mode outline --format json` process (spawn, socket, daemon, Chrome), in ms. Cold is the first read of each URL after the daemon started; warm is 10 further reads. Warm statistics cover successful reads only; every failure is listed in the last column.

| Site | Cold ms | Warm ok/N | p50 ms | p95 ms | max ms | Failures |
|---|---:|---:|---:|---:|---:|---|
| https://example.com/ | 520 | 10/10 | 509 | 648 | 648 | none |
| https://news.ycombinator.com/ | 1490 | 10/10 | 1276 | 1808 | 1808 | none |
| https://en.wikipedia.org/wiki/Barranquilla | 1767 | 10/10 | 1762 | 1939 | 1939 | none |
| https://github.com/juandarn/tokk | 1944 | 10/10 | 1828 | 3559 | 3559 | none |
| https://www.mercadolibre.com.co/ | 3143 | 10/10 | 5250 | 6082 | 6082 | none |
| https://www.avianca.com/ | 2717 | 10/10 | 2490 | 9621 | 9621 | none |
| https://www.bbc.com/mundo | 2765 | 10/10 | 2528 | 11485 | 11485 | none |
| https://developer.mozilla.org/ | 1478 | 10/10 | 1129 | 16654 | 16654 | none |

## Tokens

Approximate tokens = bytes / 4 for every payload. Cells show tokens, then how many times larger the payload is than the tokk outline. tokk covers every outline page of the URL.

| Site | tokk (pages) | raw HTML | CDP AX tree | innerText | Playwright MCP snapshot | agent-browser snapshot | agent-browser snapshot -i |
|---|---:|---:|---:|---:|---:|---:|---:|
| https://example.com/ | 27 (1) | 144 (5.3x) | 4860 (180.0x) | 325 (12.0x) | 414 (15.3x) | 372 (13.8x) | 7 (0.3x) |
| https://news.ycombinator.com/ | 2183 (4) | 8108 (3.7x) | 141955 (65.0x) | 962 (0.4x) | 11138 (5.1x) | 6805 (3.1x) | 4169 (1.9x) |
| https://en.wikipedia.org/wiki/Barranquilla | 22025 (32) | 293517 (13.3x) | 1938648 (88.0x) | 35222 (1.6x) | 147397 (6.7x) | 115254 (5.2x) | 32850 (1.5x) |
| https://github.com/juandarn/tokk | 1586 (3) | 61443 (38.7x) | 99510 (62.7x) | 616 (0.4x) | 5756 (3.6x) | 4975 (3.1x) | 3111 (2.0x) |
| https://www.mercadolibre.com.co/ | n/m | 119231 (n/a) | 128830 (n/a) | 1103 (n/a) | 140 (n/a) | 67 (n/a) | 47 (n/a) |
| https://www.avianca.com/ | 20 (1) | n/m | n/m | n/m | 119 (6.0x) | 76 (3.8x) | 11 (0.6x) |
| https://www.bbc.com/mundo | 4616 (4) | 114613 (24.8x) | 145727 (31.6x) | 2279 (0.5x) | 11546 (2.5x) | 9610 (2.1x) | 4126 (0.9x) |
| https://developer.mozilla.org/ | 2103 (3) | 29655 (14.1x) | 63182 (30.0x) | 1183 (0.6x) | 4407 (2.1x) | 3291 (1.6x) | 1368 (0.7x) |
| median ratio |  | 13.7x | 63.9x | 0.5x | 5.1x | 3.1x | 0.9x |

## Parallelism

All sites read one after another vs. all of them at once as concurrent `tokk read` processes. The daemon allows 4 concurrent reads; the rest queue.

| Round | Sequential ms | Concurrent ms | Speedup |
|---:|---:|---:|---:|
| 1 | 90950 | 58893 | 1.54x |
| 2 | 24426 | 13380 | 1.83x |
| 3 | 100094 | 55779 | 1.79x |
| median | 90950 | 55779 | 1.79x |

## Memory

RSS (resident set, shared pages counted per process) of the daemon and the sum of all its descendant processes (Chrome), by PID tree.

| Phase | Daemon RSS MB | Chrome RSS MB | Chrome procs | Total MB |
|---|---:|---:|---:|---:|
| idle | 15.0 | 299.1 | 5 | 314.1 |
| after sequential pass | 20.6 | 399.2 | 5 | 419.9 |
| peak during parallel pass | 21.8 | 1505.0 | 11 | 1526.7 |

## Not measured

No tool was skipped; individual cells that could not be measured are listed in Notes.

## Notes

- Playwright MCP server version 1.66.0-alpha-2026-12-10 (npx @playwright/mcp@latest --headless --isolated --browser chrome), tool browser_snapshot after browser_navigate; payload is the tool's full text result.
- Cold means the first read of that URL after the daemon started. Chrome itself starts with the daemon, so browser spawn time is not in any latency number. Each read uses a fresh incognito context, so there is no shared HTTP cache between reads; cold vs. warm differs only by DNS, TLS session and server/CDN state.
- Latency is wall time of the `tokk read` client process (spawn, socket round trip, page load, outline). Warm reads are interleaved across sites, not back to back per site.
- The daemon admits 4 concurrent reads (daemon.MaxConcurrentReads); with 8 concurrent clients the rest queue, so the speedup ceiling is about 4.
- Memory is RSS from `ps`: shared pages are counted once per process, so the Chrome sum overstates unique memory. Peak is the largest total seen by 100 ms polling during the concurrent passes.
- tokk payload is the JSON stdout of `tokk read --mode outline --format json`, summed over every outline page (60 entries per page); page 1 alone is in the raw JSON. Baselines come from a separate headless Chrome, loaded to the same load event tokk waits for, with HTTP errors recorded as not measured.
- Tokens are bytes / 4 everywhere. This is a rough estimator, not a real tokenizer.
- Every `--page N` request makes the daemon load the URL again and cut page N from a fresh outline (server dispatch calls Outline per request), so reading a P-page outline costs P page loads and the outline can change between pages.
- Round-to-round variance is high (real network, third-party sites); read the per-round rows, not just the median. A round with one slow site dominates both the sequential and the concurrent wall time.
- Sites can serve different content to different clients: where Playwright MCP or agent-browser return a few dozen tokens while tokk or the raw HTML return thousands for the same URL, that tool most likely received a bot challenge or interstitial. This was not verified by looking at the pages.
- tokk payload for https://en.wikipedia.org/wiki/Barranquilla: page 17 retried once after timeout (second try: ok). page 18 retried once after timeout (second try: ok)..
- tokk payload for https://www.mercadolibre.com.co/: page 1 retried once after timeout (second try: ok). page 3 retried once after timeout (second try: timeout)..
- tokk payload for https://www.mercadolibre.com.co/ not measured: page 3: timeout page did not load within 30s
- raw HTML for https://www.avianca.com/ not measured: getResponseBody: context deadline exceeded
- CDP AX tree for https://www.avianca.com/ not measured: getFullAXTree: context deadline exceeded
- innerText for https://www.avianca.com/ not measured: eval: context deadline exceeded
- tokk payload for https://developer.mozilla.org/: outline page count changed between reads; summed 3 pages..
