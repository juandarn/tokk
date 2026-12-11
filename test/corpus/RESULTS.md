# tokk eval corpus results

Reproduce:

```
go run ./test/corpus/cmd/tokk-eval -dir test/corpus
```

Run 2026-12-11 against tokk `e662fcf` (tokk 0.1.0-m1 (schema v1)), 56 sites, up to 10 pages each, 3 sites at a time. Browser: Chrome/158.0.8127.109. Tranco list 8PNVV.

## Headline

| Metric | Value |
|---|---|
| Action recall (all sites) | 57.5% (100/174) |
| Action recall (sites that returned a page) | 82.0% (100/122) |
| Median tokens-to-find | 665 |
| Sites failing | 28.6% (16/56) |
| Sites partial | 2 |
| Unnamed interactive ratio (fully read sites, 22) | 0.5% |
| Unnamed interactive ratio (all sites, upper bound) | 0.9% |

## By action type

| Type | Actions | Found | Recall | Median tokens |
|---|---|---|---|---|
| search_input | 36 | 12 | 33.3% | 573.5 |
| search_submit | 7 | 2 | 28.6% | 489 |
| login | 51 | 29 | 56.9% | 665 |
| signup | 16 | 13 | 81.2% | 665 |
| cart | 12 | 6 | 50.0% | 714.5 |
| main_nav | 31 | 22 | 71.0% | 709.5 |
| primary_cta | 7 | 6 | 85.7% | 599.5 |
| language_or_region | 3 | 3 | 100.0% | 567 |
| cookie_consent | 11 | 7 | 63.6% | 917 |
| ax_missing actions | 13 | 0 | 0.0% | - |

## Failures by reason

| Reason | Sites |
|---|---|
| http_403 (failed) | 3 |
| network_error (failed) | 1 |
| timeout (failed) | 12 |
| timeout (partial) | 2 |

## All sites

| Site | Status | Found | Pages read | Tokens | Latency p1 (ms) |
|---|---|---|---|---|---|
| google | ok | 2/2 | 1/1 | 254 | 5233 |
| microsoft | failed | 0/3 | 0/0 | 0 | - |
| apple | ok | 2/3 | 3/3 | 2043 | 8852 |
| amazon | ok | 0/4 | 1/1 | 0 | 5720 |
| github | ok | 2/3 | 3/3 | 2150 | 16769 |
| wikipedia | ok | 3/3 | 1/1 | 509 | 1034 |
| netflix | ok | 3/3 | 1/2 | 725 | 15155 |
| bing | ok | 1/2 | 1/1 | 151 | 3786 |
| pinterest | ok | 3/3 | 1/1 | 673 | 13992 |
| wordpress-org | ok | 2/3 | 2/2 | 1090 | 11325 |
| yahoo | failed | 0/3 | 0/0 | 0 | - |
| spotify | ok | 3/3 | 4/5 | 2527 | 12779 |
| opera | ok | 2/2 | 1/3 | 649 | 4481 |
| roblox | ok | 2/2 | 1/1 | 413 | 11668 |
| vimeo | ok | 3/3 | 1/3 | 707 | 11642 |
| baidu | failed | 0/3 | 0/0 | 0 | - |
| epicgames | ok | 4/4 | 1/2 | 575 | 9106 |
| intuit | ok | 2/2 | 1/3 | 733 | 15392 |
| yandex | failed | 0/3 | 0/0 | 0 | - |
| chatgpt | ok | 3/3 | 1/1 | 361 | 2774 |
| openai | ok | 4/4 | 3/3 | 2025 | 7894 |
| samsung | ok | 2/4 | 3/3 | 2223 | 12666 |
| dropbox | ok | 3/3 | 1/3 | 655 | 14767 |
| archive-org | ok | 3/3 | 1/1 | 199 | 1954 |
| shopify | ok | 3/3 | 1/3 | 673 | 4428 |
| cnn | failed | 0/3 | 0/0 | 0 | - |
| discord | ok | 3/3 | 1/2 | 624 | 17924 |
| theguardian | ok | 3/3 | 8/12 | 9077 | 17109 |
| ebay | failed | 0/4 | 0/0 | 0 | - |
| medium | ok | 2/2 | 1/1 | 200 | 3683 |
| bbc | partial | 1/3 | 2/8 | 2151 | 3570 |
| oracle | failed | 0/4 | 0/0 | 0 | - |
| stripe | ok | 4/4 | 1/6 | 665 | 9362 |
| weather | ok | 2/2 | 1/4 | 674 | 24620 |
| twitch | failed | 0/3 | 0/0 | 0 | - |
| canva | ok | 4/4 | 1/4 | 917 | 7572 |
| nvidia | partial | 1/3 | 3/7 | 3876 | 19435 |
| dell | ok | 3/4 | 4/4 | 2516 | 7776 |
| bloomberg | failed | 0/3 | 0/0 | 0 | - |
| aliexpress | failed | 0/4 | 0/0 | 0 | - |
| temu | ok | 0/3 | 1/1 | 0 | 2897 |
| duolingo | ok | 3/3 | 1/3 | 567 | 17293 |
| indeed | ok | 2/2 | 1/1 | 320 | 14412 |
| duckduckgo | ok | 3/3 | 1/1 | 469 | 24479 |
| walmart | ok | 3/3 | 1/1 | 492 | 19711 |
| stackoverflow | failed | 0/4 | 0/0 | 0 | - |
| target | ok | 0/3 | 1/1 | 0 | 25944 |
| ikea | ok | 4/4 | 1/9 | 769 | 9819 |
| nike | ok | 2/3 | 1/1 | 526 | 11444 |
| globo | failed | 0/2 | 0/0 | 0 | - |
| olx-br | failed | 0/4 | 0/0 | 0 | - |
| eltiempo | failed | 0/3 | 0/0 | 0 | - |
| mercadolibre-co | failed | 0/4 | 0/0 | 0 | - |
| falabella-co | failed | 0/2 | 0/0 | 0 | - |
| rappi-co | ok | 4/4 | 4/4 | 2432 | 9692 |
| exito | ok | 4/4 | 1/8 | 638 | 22708 |

## Worst sites

| Site | Recall | Why |
|---|---|---|
| aliexpress | 0/4 | failed: timeout (page did not load within 30s) |
| baidu | 0/3 | failed: timeout (page did not load within 30s) |
| bloomberg | 0/3 | failed: timeout (page did not load within 30s) |
| cnn | 0/3 | failed: timeout (page did not load within 30s) |
| ebay | 0/4 | failed: http_403 (main document answered HTTP 403) |
| eltiempo | 0/3 | failed: timeout (page did not load within 30s) |
| falabella-co | 0/2 | failed: timeout (page did not load within 30s) |
| globo | 0/2 | failed: timeout (page did not load within 30s) |
| mercadolibre-co | 0/4 | failed: timeout (page did not load within 30s) |
| microsoft | 0/3 | failed: timeout (page did not load within 30s) |
