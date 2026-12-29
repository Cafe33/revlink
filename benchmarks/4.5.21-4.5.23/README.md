# RevLink 4.5.21–4.5.23 | 12 balancers on two logical CPUs

72 local measurement intervals with 1,920 concurrent client sessions. All echo checks passed. Each process handled 160 client sessions. Six groups preferred direct and six preferred reverse. Each had a backup.

| Version | TCP/TLS burst Mbps | TCP/TLS CPU at 230 Mbps | HTTPS/H2 burst Mbps | HTTPS/H2 CPU at 230 Mbps |
|---|---:|---:|---:|---:|
| 4.5.21 | 2101 | 70.2% | 1393 | 110.6% |
| 4.5.22 | 2128 | 71.3% | 1316 | 116.9% |
| 4.5.23 | 2174 | 73.3% | 1362 | 111.6% |

Medians. One fully busy logical CPU is 100%. Rates count one direction of verified echo traffic. Burst and fixed-rate CPU columns come from different trials. CPU time varied substantially between runs. The tests do not establish a general slowdown from 4.5.22 or identify the cause of any specific production incident.

At around 115 Mbps per direction on 4.5.23, reducing the bulk application message size from 32 KiB to 1 KiB increased CPU from 42.7% to 118.3%. These sizes are application writes, not network packets.

[All measurements](results.csv) · [Medians](medians.csv) · [Read-only Linux diagnostic](revlink-check.py)

## Reproduction and limits

Use the matching source revision for each version. The harness changes only the test listener binding in group.go. Each test file belongs in its own run. Use an isolated Windows machine with sufficient free ports.

Windows local loopback. Compare Go source builds 4.5.21, 22 and 23. To reproduce a case, copy only that case's test file into a fresh matching src, change group.go customer listener from ":"+strconv.Itoa(port) to "127.0.0.1:"+strconv.Itoa(port) for local isolation, and run `go test -count=1 -run TestServerLab -v .` Requires 8 logical processors. No deployment.
Each group has a direct and reverse route, with alternating primary. 12 child processes restricted to logical CPUs 0 and 2, test driver and peers use other CPUs. 160 sessions per group, 1920 total. TCP uses two connected Iran-side sockets per logical session, plus spares. H2 multiplexes streams.
TCP: 21,22,23 then 23,22,21 (r prefix). H2: 21,22,23 (h prefix), separate run. All report verified echo traffic. Burst uses 192 large clients and 1728 small clients. Mbps counts payload in one direction; each payload echoed in full. CPU% sums Iran processes, 200 is full. rss is sum of working sets in MiB, may count shared pages more than once. p95ms measures third echo from small clients, not Internet ping. Values near zero are limited by clock resolution.
x prefix: same byte volume and 5 second schedule, varying large message size only, 32/4/1/1/4/32 KiB. CPU time excludes initial opening. No Cloudflare, GRE, ICMP, packet loss, WAN latency, or Linux-specific kernel optimization simulated.
revlink-check.py is optional read-only Linux diagnostics; run with python3 on Iran. Not executed on production.

## Linux diagnostic

Run `python3 revlink-check.py` on Iran with read permissions for process counters and journal logs. It samples for 20 seconds without restarting services. Network counters are host-wide. Route deltas require at least two log entries per route. Review output before sharing.
