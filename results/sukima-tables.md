# Every cell

Pinned to 2 CPUs, 16 closed loop clients, 3 runs per cell. Made with experiments/summarize.py.

## sukima's cells, two PyTorch builds (results/sukima.jsonl)

| runtime | workers x threads | idle threads | req/s (runs) | p99 ms | req/s while profiled |
|---|---|---|---|---|---|
| libomp | 1 x 2 | default | 314 (313 to 316) | 54 | 314 (311 to 315) |
| libomp | 1 x 2 | passive | 216 (216 to 220) | 87 | 215 (214 to 216) |
| libomp | 2 x 1 | default | 380 (378 to 389) | 54 | 388 (378 to 396) |
| libomp | 2 x 1 | passive | 380 (378 to 386) | 52 | 377 (371 to 379) |
| libomp | 2 x 2 | default | 307 (296 to 308) | 175 | 304 (304 to 308) |
| libomp | 2 x 2 | passive | 244 (231 to 248) | 74 | 243 (238 to 245) |
| libomp | 4 x 2 | default | 199 (184 to 200) | 94 | 196 (180 to 197) |
| libomp | 4 x 2 | passive | 223 (217 to 225) | 85 | 221 (216 to 224) |
| libgomp | 1 x 2 | default | 307 (306 to 312) | 56 | 307 (301 to 307) |
| libgomp | 1 x 2 | passive | 222 (219 to 223) | 98 | 219 (212 to 220) |
| libgomp | 2 x 1 | default | 382 (374 to 392) | 52 | 380 (377 to 386) |
| libgomp | 2 x 1 | passive | 371 (369 to 374) | 54 | 379 (364 to 383) |
| libgomp | 2 x 2 | default | 5 (5 to 5) | 3080 | 5 (5 to 5) |
| libgomp | 2 x 2 | passive | 248 (245 to 248) | 72 | 244 (242 to 248) |
| libgomp | 4 x 2 | default | 22 (6 to 29) | 1717 | 6 (5 to 54) |
| libgomp | 4 x 2 | passive | 230 (228 to 230) | 77 | 229 (223 to 229) |

| runtime | workers x threads | idle threads | CPUs busy | threads waiting for a CPU | CPU ms per request | voluntary switches/s | preemptions/s |
|---|---|---|---|---|---|---|---|
| libomp | 1 x 2 | default | 2.00 | 0.16 | 6.4 | 1,838 | 1,737 |
| libomp | 1 x 2 | passive | 1.43 | 0.09 | 6.7 | 20,788 | 162 |
| libomp | 2 x 1 | default | 1.96 | 0.33 | 5.0 | 2,322 | 1,724 |
| libomp | 2 x 1 | passive | 1.91 | 0.48 | 5.1 | 2,228 | 1,649 |
| libomp | 2 x 2 | default | 2.00 | 2.11 | 6.6 | 1,701 | 2,169 |
| libomp | 2 x 2 | passive | 1.98 | 1.60 | 8.1 | 25,579 | 29,904 |
| libomp | 4 x 2 | default | 2.00 | 6.15 | 10.2 | 908 | 23,346 |
| libomp | 4 x 2 | passive | 2.00 | 5.28 | 9.0 | 22,672 | 9,214 |
| libgomp | 1 x 2 | default | 2.00 | 0.21 | 6.5 | 1,839 | 1,732 |
| libgomp | 1 x 2 | passive | 1.44 | 0.09 | 6.5 | 21,743 | 109 |
| libgomp | 2 x 1 | default | 1.94 | 0.38 | 5.1 | 2,292 | 1,721 |
| libgomp | 2 x 1 | passive | 1.93 | 0.47 | 5.1 | 2,256 | 1,706 |
| libgomp | 2 x 2 | default | 2.00 | 2.02 | 380.9 | 22 | 680 |
| libgomp | 2 x 2 | passive | 1.96 | 1.55 | 8.0 | 24,696 | 26,119 |
| libgomp | 4 x 2 | default | 2.00 | 6.03 | 363.6 | 27 | 684 |
| libgomp | 4 x 2 | passive | 2.00 | 5.30 | 8.7 | 23,046 | 9,612 |

threads dropped by the profiler, all runs: 0

## The libgomp build, as it is and with libomp preloaded (results/runtime-swap.jsonl)

| runtime | workers x threads | idle threads | req/s (runs) | p99 ms | req/s while profiled |
|---|---|---|---|---|---|
| libgomp | 1 x 2 | default | 300 (289 to 307) | 72 | 306 (303 to 307) |
| libgomp | 1 x 2 | passive | 224 (219 to 225) | 90 | 223 (216 to 223) |
| libgomp | 2 x 1 | default | 378 (372 to 384) | 54 | 374 (368 to 387) |
| libgomp | 2 x 1 | passive | 372 (362 to 382) | 54 | 369 (363 to 375) |
| libgomp | 2 x 2 | default | 5 (5 to 5) | 3080 | 5 (5 to 54) |
| libgomp | 2 x 2 | passive | 241 (236 to 250) | 78 | 238 (221 to 239) |
| libgomp | 4 x 2 | default | 7 (5 to 9) | 3132 | 18 (5 to 25) |
| libgomp | 4 x 2 | passive | 207 (207 to 222) | 95 | 211 (209 to 227) |
| libgomp-swapped-for-libomp | 1 x 2 | default | 304 (302 to 311) | 62 | 306 (245 to 311) |
| libgomp-swapped-for-libomp | 1 x 2 | passive | 212 (208 to 221) | 94 | 216 (196 to 219) |
| libgomp-swapped-for-libomp | 2 x 1 | default | 367 (342 to 383) | 56 | 380 (366 to 380) |
| libgomp-swapped-for-libomp | 2 x 1 | passive | 374 (345 to 378) | 53 | 374 (352 to 378) |
| libgomp-swapped-for-libomp | 2 x 2 | default | 297 (272 to 298) | 179 | 296 (186 to 298) |
| libgomp-swapped-for-libomp | 2 x 2 | passive | 230 (220 to 243) | 81 | 233 (203 to 236) |
| libgomp-swapped-for-libomp | 4 x 2 | default | 189 (184 to 196) | 99 | 177 (163 to 181) |
| libgomp-swapped-for-libomp | 4 x 2 | passive | 218 (217 to 222) | 87 | 214 (214 to 221) |

| runtime | workers x threads | idle threads | CPUs busy | threads waiting for a CPU | CPU ms per request | voluntary switches/s | preemptions/s |
|---|---|---|---|---|---|---|---|
| libgomp | 1 x 2 | default | 2.00 | 0.20 | 6.5 | 1,838 | 1,746 |
| libgomp | 1 x 2 | passive | 1.46 | 0.07 | 6.6 | 21,865 | 128 |
| libgomp | 2 x 1 | default | 1.95 | 0.39 | 5.1 | 2,198 | 1,663 |
| libgomp | 2 x 1 | passive | 1.91 | 0.45 | 5.2 | 2,210 | 1,670 |
| libgomp | 2 x 2 | default | 2.00 | 2.02 | 380.9 | 22 | 682 |
| libgomp | 2 x 2 | passive | 1.91 | 1.41 | 8.0 | 24,001 | 20,083 |
| libgomp | 4 x 2 | default | 2.00 | 5.96 | 110.3 | 134 | 705 |
| libgomp | 4 x 2 | passive | 2.00 | 5.14 | 9.5 | 21,235 | 9,514 |
| libgomp-swapped-for-libomp | 1 x 2 | default | 2.00 | 0.15 | 6.5 | 1,818 | 1,700 |
| libgomp-swapped-for-libomp | 1 x 2 | passive | 1.45 | 0.07 | 6.7 | 21,047 | 118 |
| libgomp-swapped-for-libomp | 2 x 1 | default | 1.95 | 0.38 | 5.1 | 2,275 | 1,718 |
| libgomp-swapped-for-libomp | 2 x 1 | passive | 1.94 | 0.41 | 5.2 | 2,258 | 1,746 |
| libgomp-swapped-for-libomp | 2 x 2 | default | 2.00 | 2.11 | 6.8 | 1,617 | 2,181 |
| libgomp-swapped-for-libomp | 2 x 2 | passive | 1.97 | 1.56 | 8.4 | 24,398 | 27,352 |
| libgomp-swapped-for-libomp | 4 x 2 | default | 2.00 | 6.16 | 11.3 | 805 | 23,173 |
| libgomp-swapped-for-libomp | 4 x 2 | passive | 2.00 | 5.06 | 9.3 | 21,944 | 10,911 |

threads dropped by the profiler, all runs: 0

## Spin count, profiled runs only (results/spincount.jsonl)

| runtime | workers x threads | idle threads | req/s (runs) | p99 ms | req/s while profiled |
|---|---|---|---|---|---|
| libgomp | 2 x 2 | spin-0 | - | 73 | 244 (234 to 244) |
| libgomp | 2 x 2 | spin-1000 | - | 85 | 205 (204 to 206) |
| libgomp | 2 x 2 | spin-10000 | - | 218 | 82 (81 to 102) |
| libgomp | 2 x 2 | spin-30000 | - | 454 | 36 (36 to 85) |
| libgomp | 2 x 2 | spin-100000 | - | 1240 | 13 (13 to 39) |
| libgomp | 2 x 2 | default-300000 | - | 3080 | 5 (5 to 5) |
| libgomp | 2 x 2 | spin-1000000 | - | 859 | 61 (5 to 90) |

| runtime | workers x threads | idle threads | CPUs busy | threads waiting for a CPU | CPU ms per request | voluntary switches/s | preemptions/s |
|---|---|---|---|---|---|---|---|
| libgomp | 2 x 2 | spin-0 | 1.94 | 1.51 | 8.0 | 24,576 | 24,328 |
| libgomp | 2 x 2 | spin-1000 | 1.99 | 1.66 | 9.7 | 20,709 | 16,181 |
| libgomp | 2 x 2 | spin-10000 | 2.00 | 1.85 | 24.3 | 8,136 | 3,879 |
| libgomp | 2 x 2 | spin-30000 | 2.00 | 1.94 | 55.2 | 3,600 | 1,489 |
| libgomp | 2 x 2 | spin-100000 | 2.00 | 1.98 | 153.8 | 1,120 | 677 |
| libgomp | 2 x 2 | default-300000 | 2.00 | 2.02 | 380.9 | 24 | 681 |
| libgomp | 2 x 2 | spin-1000000 | 2.00 | 2.08 | 32.8 | 375 | 717 |

threads dropped by the profiler, all runs: 0
