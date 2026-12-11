# tokk eval corpus results

Reproduce:

```
go run ./test/corpus/cmd/tokk-eval -dir test/corpus
```

Run 2026-12-11 against tokk `1ce42b8` (tokk 0.1.0-m1 (schema v1)), 55 sites, up to 10 pages each, 3 sites at a time. Browser: Chrome/158.0.8127.109. Tranco list 8PNVV.

## Headline

| Metric | Value |
|---|---|
| Action recall (all sites) | 51.2% (82/160) |
| Action recall (sites that returned a page) | 91.1% (82/90) |
| Median tokens-to-find | 665 |
| Sites failing | 45.5% (25/55) |
| Sites partial | 0 |
| Unnamed interactive ratio (fully read sites, 12) | 0.0% |
| Unnamed interactive ratio (all sites, upper bound) | 1.2% |

## By action type

| Type | Actions | Found | Recall | Median tokens |
|---|---|---|---|---|
| search_input | 23 | 10 | 43.5% | 655 |
| search_submit | 5 | 2 | 40.0% | 489 |
| login | 48 | 21 | 43.8% | 665 |
| signup | 17 | 12 | 70.6% | 669 |
| cart | 10 | 6 | 60.0% | 717.5 |
| main_nav | 32 | 18 | 56.2% | 689.5 |
| primary_cta | 7 | 5 | 71.4% | 624 |
| language_or_region | 4 | 2 | 50.0% | 617 |
| cookie_consent | 14 | 6 | 42.9% | 791 |
| ax_missing actions | 0 | 0 | 0.0% | - |

## Failures by reason

| Reason | Sites |
|---|---|
| http_403 (failed) | 3 |
| network_error (failed) | 1 |
| timeout (failed) | 21 |

## All sites

| Site | Status | Found | Pages read | Tokens | Latency p1 (ms) |
|---|---|---|---|---|---|
| google | ok | 2/2 | 1/1 | 254 | 6350 |
| microsoft | failed | 0/2 | 0/0 | 0 | - |
| apple | ok | 2/2 | 1/3 | 785 | 8897 |
| amazon | ok | 0/4 | 1/1 | 0 | 3086 |
| github | ok | 2/2 | 1/3 | 831 | 27951 |
| wikipedia | ok | 3/3 | 1/1 | 509 | 3842 |
| netflix | ok | 3/3 | 1/2 | 725 | 13068 |
| pinterest | ok | 3/3 | 1/1 | 679 | 10875 |
| wordpress-org | ok | 2/2 | 1/2 | 737 | 7167 |
| yahoo | ok | 2/2 | 1/2 | 737 | 14351 |
| spotify | ok | 3/3 | 1/5 | 612 | 29053 |
| opera | ok | 2/2 | 1/3 | 649 | 13181 |
| roblox | failed | 0/2 | 0/0 | 0 | - |
| vimeo | ok | 3/3 | 1/3 | 706 | 25551 |
| baidu | failed | 0/2 | 0/0 | 0 | - |
| epicgames | ok | 4/4 | 1/2 | 575 | 14647 |
| intuit | failed | 0/2 | 0/0 | 0 | - |
| yandex | failed | 0/2 | 0/0 | 0 | - |
| chatgpt | ok | 3/3 | 1/1 | 353 | 4831 |
| reddit | failed | 0/3 | 0/0 | 0 | - |
| openai | failed | 0/4 | 0/0 | 0 | - |
| samsung | ok | 2/2 | 1/3 | 763 | 19991 |
| dropbox | ok | 3/3 | 1/3 | 657 | 15859 |
| archive-org | ok | 3/3 | 1/1 | 199 | 3750 |
| shopify | ok | 3/3 | 1/3 | 673 | 3000 |
| cnn | failed | 0/4 | 0/0 | 0 | - |
| discord | ok | 3/3 | 1/2 | 624 | 25996 |
| theguardian | ok | 3/3 | 8/12 | 9080 | 17347 |
| medium | ok | 2/2 | 1/1 | 274 | 17670 |
| bbc | failed | 0/2 | 0/0 | 0 | - |
| oracle | failed | 0/4 | 0/0 | 0 | - |
| stripe | ok | 4/4 | 1/6 | 665 | 15899 |
| weather | failed | 0/2 | 0/0 | 0 | - |
| twitch | failed | 0/3 | 0/0 | 0 | - |
| canva | ok | 4/4 | 1/4 | 917 | 14761 |
| booking | ok | 0/3 | 1/1 | 0 | 3980 |
| nvidia | failed | 0/3 | 0/0 | 0 | - |
| dell | ok | 3/4 | 4/4 | 2519 | 17105 |
| bloomberg | failed | 0/2 | 0/0 | 0 | - |
| aliexpress | failed | 0/3 | 0/0 | 0 | - |
| duolingo | failed | 0/3 | 0/0 | 0 | - |
| indeed | failed | 0/2 | 0/0 | 0 | - |
| duckduckgo | ok | 3/3 | 1/1 | 469 | 16780 |
| walmart | ok | 3/3 | 1/1 | 492 | 26201 |
| stackoverflow | failed | 0/4 | 0/0 | 0 | - |
| target | failed | 0/3 | 0/0 | 0 | - |
| ikea | ok | 4/4 | 1/9 | 769 | 27330 |
| nike | failed | 0/2 | 0/0 | 0 | - |
| globo | failed | 0/3 | 0/0 | 0 | - |
| olx-br | failed | 0/3 | 0/0 | 0 | - |
| eltiempo | failed | 0/3 | 0/0 | 0 | - |
| mercadolibre-co | failed | 0/4 | 0/0 | 0 | - |
| falabella-co | failed | 0/3 | 0/0 | 0 | - |
| rappi-co | ok | 4/4 | 4/4 | 2272 | 8238 |
| exito | ok | 4/4 | 1/8 | 638 | 15592 |

## Worst sites

| Site | Recall | Why |
|---|---|---|
| aliexpress | 0/3 | failed: timeout (page did not load within 30s) |
| baidu | 0/2 | failed: timeout (page did not load within 30s) |
| bbc | 0/2 | failed: timeout (page did not load within 30s) |
| bloomberg | 0/2 | failed: timeout (page did not load within 30s) |
| cnn | 0/4 | failed: timeout (page did not load within 30s) |
| duolingo | 0/3 | failed: timeout (page did not load within 30s) |
| eltiempo | 0/3 | failed: timeout (page did not load within 30s) |
| falabella-co | 0/3 | failed: timeout (page did not load within 30s) |
| globo | 0/3 | failed: timeout (page did not load within 30s) |
| indeed | 0/2 | failed: http_403 (main document answered HTTP 403) |
