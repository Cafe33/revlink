# RevLink 4.5.23 local load test

Windows loopback with GOMAXPROCS=2. Four runs per build per scenario in ABBA ABBA order. One balancer, two failing direct TCP endpoints and a reverse TCP/TLS echo route. Each run opened 256 sessions in waves of eight every 5 ms. 64 clients exchanged 128 x 32 KiB and 192 exchanged 16 x 512 bytes. All payloads were checked. Rates count 257.5 MiB once per run, including client setup. P95 measures the first echo from dial start. CPU seconds cover both peers, echo server and test clients within the same process. Allocation totals are cumulative, not peak RAM.

The pressure scenario explicitly sets the constrained flag and a 6764 KiB scratch budget. This isolates buffer behavior. It does not simulate physical RAM exhaustion. The benchmark does not exercise Linux-specific TCP batching or production memory tuning, the public network, or twelve simultaneous balancers. It does not predict customer throughput or prove any cause on the server.

To repeat, use the same load523_windows_test.go in both source directories on an isolated Windows test host. Set LOAD523=1, GOMAXPROCS=2 and PRESSURE523=0 or 1. Run go test -count=1 -run '^TestLoad523$' -v . The production group listener binds a temporary wildcard port during this test.

| Scenario | Version | Run | CPU s | Wall s | Mbps | First echo p95 ms | Alloc MiB | GC |
|---|---|---|---|---|---|---|---|---|
| normal | 4.5.22 | 1 | 4.094 | 2.071 | 1043.1 | 769.36 | 81.19 | 8.0 |
| normal | 4.5.22 | 2 | 4.062 | 2.081 | 1037.8 | 764.2 | 81.34 | 8.0 |
| normal | 4.5.22 | 3 | 4.156 | 2.109 | 1024.4 | 767.57 | 81.42 | 8.0 |
| normal | 4.5.22 | 4 | 3.453 | 1.75 | 1234.1 | 571.28 | 81.59 | 8.0 |
| normal | 4.5.22 | median | 4.078 | 2.076 | 1040.45 | 765.885 | 81.38 | 8.0 |
| normal | 4.5.23 | 1 | 4.0 | 1.986 | 1087.4 | 719.23 | 81.5 | 9.0 |
| normal | 4.5.23 | 2 | 4.359 | 2.22 | 973.1 | 915.66 | 82.37 | 8.0 |
| normal | 4.5.23 | 3 | 3.891 | 1.969 | 1097.3 | 659.39 | 81.63 | 8.0 |
| normal | 4.5.23 | 4 | 4.047 | 2.064 | 1046.3 | 748.79 | 81.31 | 7.0 |
| normal | 4.5.23 | median | 4.0235 | 2.025 | 1066.85 | 734.01 | 81.565 | 8.0 |
| pressure | 4.5.22 | 1 | 6.562 | 3.317 | 651.2 | 889.59 | 57.31 | 7.0 |
| pressure | 4.5.22 | 2 | 6.828 | 3.531 | 611.7 | 991.91 | 57.07 | 7.0 |
| pressure | 4.5.22 | 3 | 6.75 | 3.458 | 624.6 | 977.33 | 56.99 | 8.0 |
| pressure | 4.5.22 | 4 | 7.016 | 3.661 | 590.1 | 1191.72 | 57.38 | 7.0 |
| pressure | 4.5.22 | median | 6.789 | 3.4945 | 618.15 | 984.62 | 57.19 | 7.0 |
| pressure | 4.5.23 | 1 | 3.859 | 1.959 | 1102.4 | 660.16 | 64.01 | 8.0 |
| pressure | 4.5.23 | 2 | 3.922 | 1.973 | 1094.9 | 675.36 | 63.9 | 8.0 |
| pressure | 4.5.23 | 3 | 3.875 | 1.993 | 1083.7 | 742.84 | 64.29 | 8.0 |
| pressure | 4.5.23 | 4 | 3.984 | 2.03 | 1064.2 | 759.33 | 64.0 | 7.0 |
| pressure | 4.5.23 | median | 3.8985 | 1.983 | 1089.3 | 709.1 | 64.005 | 8.0 |
