# RevLink 4.5.21 local load test

Linux amd64, isolated QEMU TCG on Windows, 2 emulated CPUs and 768 MiB RAM. No network adapter or BBR. Both tunnel ends and the synthetic server ran on loopback. WatTunnel 4.6.5 Linux amd64 SHA-256 fa7064996db76b88cb3b1d60ccf543f5d125ba6d8f685bb1d39d47e27a8e221f. RevLink TCP/TLS vs WatTunnel TCP default settings. Different implementations and protocols limit attribution.

Each run connected and verified 100 sessions. Sixteen downloaded 32 KiB blocks for 6 seconds. A separate established connection sent a one-byte request and received one byte every 50 ms plus response time for approximately 5 seconds. The receiver counted bytes and checked sample values. All ten runs completed without detected payload errors. CPU is summed process CPU (100% per core), RSS is summed process memory at the end of the load. Results are averages of two runs including the average of each run's p50 and p95. Run order was Wat, old, new, off, on, on, off, new, old, Wat. HTTPS used the same pin and endpoint in both cases with optional test SNI bench.example.org.

|Mode|Download runs Mbps|Mean Mbps|CPU %|RSS MiB|Echo p50 ms|Echo p95 ms|
|---|---|---:|---:|---:|---:|---:|
|WatTunnel 4.6.5|234.86, 246.87|240.87|132.6|90.0|73.39|238.16|
|RevLink 4.5.20|260.09, 251.4|255.75|109.8|45.2|12.83|170.17|
|RevLink 4.5.21|312.61, 297.55|305.08|111.1|45.2|11.34|130.48|
|4.5.21 HTTPS SNI off|102.08, 156.38|129.23|130.8|72.8|72.34|240.56|
|4.5.21 HTTPS SNI on|173.04, 163.38|168.21|128.4|73.4|69.42|271.04|

An earlier development build using unconditional bulk admission under load averaged 124.36 Mbps with SNI off and 98.05 Mbps with SNI on. The scheduler changed between builds, so those measurements are excluded from the table.

Short runs in emulation are noisy. Neither a WAN speed prediction nor an Instagram or Telegram test. SNI results are descriptive only. This experiment measures the live data path separately from the dashboard's built-in test. For a reproducible functional check of the latter use go test -run 521 -v in src.
