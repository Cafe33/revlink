# RevLink experimental Linux amd64 preview
Existing menu and service commands are unchanged. No installer. Do not replace active services for a trial.
chmod +x preview460-linux-amd64

## Directional TCP split
Only use over two existing authenticated encrypted routes with distinct forwarded ports to the same exit. Restrict both public forwarding ports to trusted sources. The helper authenticates entry using a challenge per leg but does not encrypt payload or verify exit identity itself.
Generate once with umask 077; openssl rand -hex 32 > split.key
Copy that file securely to the other host. Keep it private.
Kharej (start first, target 127.0.0.1:6001):
./preview460-linux-amd64 split-exit 26001 26002 6001 split.key
Iran (local client connects to 127.0.0.1:16001):
./preview460-linux-amd64 split-entry 26001 26002 16001 split.key
Upload via 26001 and download via 26002. Each must already forward to its matching exit loopback port. No failover. Up to 256 simultaneous sessions. Half-close grace 120 seconds. Ctrl+C stops the helper.

## Multiple groups in one process
./preview460-linux-amd64 multi-entry /absolute/group1 /absolute/group2
Only use trusted, separate, inactive group-entry directories containing routes.json and keys, distinct ports, no GRE/IPIP. Same public listeners and firewall behavior as group-entry. Run in a test environment. No systemd migration, individual service actions or automatic restart. Inspect logs for individual failures. Shared process failure affects every group.
