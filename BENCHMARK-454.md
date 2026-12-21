# RevLink 4.5.4 local comparison

Linux x86_64 under QEMU TCG on Windows, two emulated cores, 768 MiB guest memory, no network adapter. BBR was unavailable. Both endpoints and a synthetic TCP source ran inside the guest on loopback. The sender kept writing 32 KiB blocks. No data was fetched from the internet during the tests. Each product used its own default direct TCP transport (RevLink TCP/TLS vs WatTunnel TCP). This compares complete applications with different transport implementations. It does not isolate a particular buffer change.

WatTunnel [v4.6.5](https://github.com/JohnWatsoon/WatTunnel/releases/tag/v4.6.5) Linux amd64 SHA-256 `fa7064996db76b88cb3b1d60ccf543f5d125ba6d8f685bb1d39d47e27a8e221f`. RevLink 4.5.3 from the previous release and 4.5.4 from this package. No WatTunnel binary is distributed here.

## 100 verified TCP sessions, four simultaneous downloads

Median of three 10-second runs, product order rotated. CPU and memory are sums of the two tunnel processes only. CPU 100% is one logical core. RSS is a snapshot, not peak memory or unique pages. The receiver counted bytes and checked sample bytes. Speed varies substantially in emulation and these ranges overlap.

| Product | Mbps (min–max) | Mbps median | CPU % | RSS idle, MiB | RSS end, MiB | CPU seconds / decimal GB |
|---|---:|---:|---:|---:|---:|---:|
| WatTunnel 4.6.5 | 289.51–336.21 | 300.16 | 140.0 | 36.0 | 62.7 | 37.31 |
| RevLink 4.5.3 | 295.25–318.44 | 316.42 | 137.2 | 27.2 | 43.1 | 34.78 |
| RevLink 4.5.4 | 301.59–323.42 | 321.31 | 135.4 | 27.1 | 41.9 | 34.07 |

## 500 and 1,000 sessions

Single exploratory run per product, added in groups of 20. Connection limit raised to 1,024 on both RevLink endpoints for this test only. LEVEL records after opening 500 and 1,000 sessions. A second round of acknowledgments checked all 1,000 sessions. Four streams then downloaded for 10 seconds. This does not measure 1,000 concurrent downloads. Separate Linux balancer test verified 256 sessions on a reverse path with the first two direct routes down.

## Recorded samples

```text
RESULT /wat idle0=36912 idle100=44704 loadKiB=61584 cpu=138.4 Mbps=289.51 cpuSecGB=38.24 bad=0
RESULT /v453 idle0=27804 idle100=44084 loadKiB=44084 cpu=137.6 Mbps=316.42 cpuSecGB=34.78 bad=0
RESULT /v454 idle0=29828 idle100=41840 loadKiB=41968 cpu=135.4 Mbps=321.31 cpuSecGB=33.71 bad=0
RESULT /v453 idle0=27764 idle100=41996 loadKiB=41996 cpu=137.2 Mbps=318.44 cpuSecGB=34.46 bad=0
RESULT /v454 idle0=27832 idle100=43112 loadKiB=42916 cpu=137.7 Mbps=323.42 cpuSecGB=34.07 bad=0
RESULT /wat idle0=37108 idle100=45364 loadKiB=66900 cpu=142.1 Mbps=336.21 cpuSecGB=33.80 bad=0
RESULT /v454 idle0=27532 idle100=41556 loadKiB=43836 cpu=135.4 Mbps=301.59 cpuSecGB=35.93 bad=0
RESULT /wat idle0=35916 idle100=44248 loadKiB=64168 cpu=140.0 Mbps=300.16 cpuSecGB=37.31 bad=0
RESULT /v453 idle0=29728 idle100=44176 loadKiB=44432 cpu=135.5 Mbps=295.25 cpuSecGB=36.71 bad=0
ENDLAB

LEVEL /v454 500 78648
LEVEL /v454 1000 127876
RESULT /v454 idle0=27668 idle1000=128004 loadKiB=128004 cpu=145.9 Mbps=432.96 cpuSecGB=26.97 bad=0
LEVEL /wat 500 84652
LEVEL /wat 1000 128668
RESULT /wat idle0=38400 idle1000=130744 loadKiB=167808 cpu=143.3 Mbps=362.85 cpuSecGB=31.59 bad=0
LEVEL /v453 500 84972
LEVEL /v453 1000 136288
RESULT /v453 idle0=29780 idle1000=136288 loadKiB=138352 cpu=115.2 Mbps=326.27 cpuSecGB=28.26 bad=0
ENDLAB
```
