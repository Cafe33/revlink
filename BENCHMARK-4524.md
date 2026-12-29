# RevLink 4.5.24 local comparison

Windows loopback. 12 balancer processes shared two logical processors. Six used a reverse primary and six a direct primary. 160 sessions each (1,920 total). Remote peers and load driver ran separately. The 4.5.24 harness simulates Linux worker selection for 12 processes on two CPUs. Linux buffer behavior and real network paths were not tested.

Medians by scenario. CPU is summed across balancers (200% capacity). Mbps counts the echo payload once. RSS is summed working set in MiB. Latency is the median of per-trial small-message p95 values. The paced runs target about 230 Mbps each way or 115 Mbps for size sweeps. Burst tests finish a fixed workload. Higher CPU during a faster burst can still mean fewer CPU seconds. H2 was run in both version orders. Few repetitions, no production guarantee.

| Scenario | Version | Runs | Mbps | CPU s | CPU % | p95 ms | RSS MiB | Errors |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| 1K | 4.5.23 | 2 | 114.29 | 6.485 | 129.085 | 31.871 | 333.85 | 0 |
| 1K | 4.5.24 | 2 | 114.79 | 5.656 | 113.095 | 3.615 | 328.3 | 0 |
| 32K | 4.5.23 | 2 | 114.845 | 2.5 | 50.01 | 1.075 | 334.9 | 0 |
| 32K | 4.5.24 | 2 | 114.825 | 2.297 | 45.94 | 0.754 | 329.35 | 0 |
| 4K | 4.5.23 | 2 | 114.815 | 4.297 | 85.935 | 1.068 | 334.95 | 0 |
| 4K | 4.5.24 | 2 | 114.815 | 3.672 | 73.435 | 0.83 | 329.55 | 0 |
| H2 burst | 4.5.23 | 6 | 1369.57 | 3.328 | 181.74 | 553.246 | 536.6 | 0 |
| H2 burst | 4.5.24 | 6 | 1145.865 | 3.734 | 176.75 | 377.953 | 532.05 | 0 |
| H2 paced | 4.5.23 | 6 | 229.64 | 5.351 | 107.03 | 1.032 | 529.05 | 0 |
| H2 paced | 4.5.24 | 6 | 229.64 | 5.031 | 100.63 | 2.597 | 523.8 | 0 |
| TCP burst | 4.5.23 | 3 | 1558.48 | 2.062 | 135.87 | 381.759 | 335.7 | 0 |
| TCP burst | 4.5.24 | 3 | 2259.15 | 1.859 | 172.08 | 320.353 | 326.9 | 0 |
| TCP paced | 4.5.23 | 3 | 229.65 | 4.281 | 85.63 | 4.15 | 335.1 | 0 |
| TCP paced | 4.5.24 | 3 | 229.65 | 3.094 | 61.88 | 0.551 | 326.4 | 0 |
