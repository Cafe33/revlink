# RevLink 4.6.0 | Linux

gRPC frame pooling is enabled. Set REVLINK_ADAPTIVE=1 for adaptive route ordering or REVLINK_QUIET_SHRINK=1 to shrink buffers after repeated small reads. Both flags default to off and are read at process start. [Optional experimental CLI modes](MODES.md) require manual setup. Existing groups remain separate.

4.5.42 introduced changes to relay buffer promotion, Linux TCP reads and Cloudflare write batching. Throughput depends on the route and workload.

Optional Linux swap (root, ext4 or XFS only): bash swap.sh on adds a system-wide 1 GiB swap file for this boot. Use bash swap.sh off to remove it. Swap is slower than RAM. The installer does not enable it.

4.6.0 uses 32 streams for SNI speed checks and smaller HTTP/2 buffers. Allow up to 512 MiB per name plus overhead.

On hosts with RevLink installed, the GitHub one-line installer opens the existing menu. Press **u** in the menu to request an upgrade. Running the local package installer explicitly installs its bundled version.

HTTP and HTTPS/H2 were tested locally in both directions with 4.5.31 on either peer. This release keeps the existing wire format and saved pairing and customer ports.

New direct HTTPS/H2 routes default to SNI off. Open an active tunnel on Iran and press **h** to configure SNI for that route.

The dashboard shows each tunnel's number, peer and customer ports on one row. Deleting a tunnel stops its service, removes its managed configuration and refreshes the list. Its listeners are released as the service stops.

The installer also attempts to start failed and inactive boot-enabled managed units, including manually stopped enabled units. Disabled units are skipped for recovery. Set REVLINK_RECOVER=0 to skip recovery. Active units reconnect during binary upgrades. Recovery checks process status, not end-to-end traffic.

Direct balancer members supporting live name changes verify their saved endpoint before SNI testing. If it fails, Iran requests the current port for that member over the authenticated outbound control connection and checks its credentials on the new port. This lookup requires a reachable paired control service and matching active session. It applies to the current test only.

## RevLink 4.5.27

On a direct balancer member with live SNI editing, the SNI test connects to that member's existing endpoint using its saved credentials. It does not negotiate a reverse callback. Other direct SNI tests require an outbound control connection and also skip callback. Reverse SNI testing keeps its existing behavior.

Removing a managed tunnel waits for systemd to stop it before removing its unit, managed restart-policy drop-in and saved state. A port owned by another service remains assigned to that service.

Full is the default benchmark profile. It uses 16 streams for protocol capacity tests and can consume substantial bandwidth. Quick and Light profiles remain available.

## RevLink 4.5.26

On Iran, open the stopped or failed balancer and use **b** to replace the active managed entry with the same customer TCP ports. A configured direct member must pass an authenticated probe before the handover. During the handover, only the matching active entry is paused. If the replacement fails, RevLink stops it and starts the previous entry. The replacement inherits the old entry's boot setting. Both TCP ports remain assigned to the selected entry. A short reconnect is expected.

## RevLink 4.5.25

On Iran, choose **Recover with fresh Kharej code** (`f`) from an active tunnel when its peer is gone. Paste a new code generated on the intended Kharej server. Retest also offers a fresh code when the saved pairing is unavailable. The menu keeps the existing customer ports.

On Iran, **Test & replace active tunnel** evaluates candidate routes before handing over the existing customer ports. The replacement must pass the tunnel probe and service checks before the change is confirmed. On failure, RevLink stops the replacement and starts the previous service again. The handover can briefly interrupt connections.

Starting an Iran tunnel checks its TCP ports and reports the owning service when available. A managed service whose customer port cannot bind exits without a restart loop.



## 4.5.24 | Busy balancers and per-member SNI

The installer also attempts to start failed and inactive boot-enabled managed units, including manually stopped enabled units. Disabled units are skipped for recovery. Set REVLINK_RECOVER=0 to skip recovery. Active units reconnect during binary upgrades. Recovery checks process status, not end-to-end traffic.

Upgrade Kharej first, then Iran. Active services restart during installation.
[Read the local CPU and throughput comparison](BENCHMARK-4524.md).

- Share Go worker capacity across multiple processes, reduce buffer allocations on short reads and prefer routes with capacity.
- On Iran, SNI settings for a paired direct balancer member using tcp, https, h2c, http, ws, wss, grpc, bound, gre, ipip, game, udp or udp-hop apply locally to new connections. Existing streams keep their session. The Cloudflare hostname stays fixed. Other route replacements may still reconnect sessions.
- When a full replacement needs the same Cloudflare origin port, release the previous route during activation and try to restore it if activation fails. An unrelated listener still owns its port.

## 4.5.23 balancer and CPU update

[Load comparison and limits](BENCHMARK-4523.md). Install on both hosts, Kharej first. Existing services restart and clients reconnect. Saved routes and ports are retained.

Reverse workers sleep until demand rises. Idle direct pools shrink, repeated connection failures back off, and spare route checks run less frequently. Recovery checks after persistent failures can be spaced up to 16 seconds apart plus probe time. A busy listener now signals local capacity separately from a broken path. Short writes bypass bulk admission. A bounded 16 KiB intermediate buffer reduces repeated reads under memory pressure. No kernel changes are required.

## 4.5.22 SNI settings

The installer also attempts to start failed and inactive boot-enabled managed units, including manually stopped enabled units. Disabled units are skipped for recovery. Set REVLINK_RECOVER=0 to skip recovery. Active units reconnect during binary upgrades. Recovery checks process status, not end-to-end traffic.

Upgrade Kharej first, then Iran. On Iran open an active tunnel and press h. For a balancer choose a member. Use 1 for Iranian and international names, 2 to test only your custom hostname or 3 for off where supported. The live table shows RTT, jitter, download and upload together. Press v to repeat the selected comparison (up to 256 MiB per row plus overhead). Results can vary with load. Choose a row and review before applying. Changes are scoped to one selected member. Coordinated replacements can reconnect sessions and keep customer ports. Use 0 to cancel.

Requires saved retest credentials. The name affects the TLS layer only. Cloudflare keeps its paired hostname and offers an active tunnel speed test. REALITY requires a name. Native links require matching peers and interface type.

## 4.5.21 performance

[Local comparison and limits](BENCHMARK-4521.md). Upgrade both hosts. Short writes bypass bulk admission. Large concurrent transfers use bounded turns with a timeout. Processes keep independent services and share a host-aware scratch budget estimate. HTTPS uses four HTTP/2 lanes when memory permits.

## Quick route tests

The dashboard defaults to Quick for new route rankings and saved retests. Press F before starting to switch between Quick and Full for the current menu session. Quick screens each direction for about 400 ms. With multiple RevLink processes and over 250 kB non-loopback traffic in 200 ms, Quick uses 200 ms single-stream trials instead. This reduces interference but cannot reserve bandwidth. Full overrides the guard. Top three confirmations use 16 streams except in Light and guarded mode. Quick confirmation transfers at most 128 MiB per direction per finalist and Full up to 512 MiB, plus overhead. Single-stream scores remain comparable across routes. See D for separate 16-stream measurements. A partial confirmation keeps the first result and reports the failure. Active tunnel speed option 6 runs 16 downloads for 10s, reporting loaded RTT and post-warmup rate. Connection setup, retries and slow networks may take longer. Use Full to compare sustained rates. REVLINK_TEST=full, light or sustain still overrides the initial mode.

The private pairing code appears in yellow on color terminals. For IP-based codes Iran reads optional Cloudflare domains from the code and skips missing domains. Only legacy Cloudflare-only codes with no embedded hostname still require input.

## Terminal layout

The Kharej pairing screen groups addresses, control and data ports, expiry in UTC and a private copyable code. The code is a single uninterrupted line and may wrap visually. On Iran the full list stays in Direct, Reverse and Cloudflare order. The Top 3 summary uses the same IDs and shows RTT, jitter and both rates. Choose a route by its ID or choose Balancer or Custom order when available. After installation use D for service details, L for recent logs and Enter to return. All existing transports remain available under the same conditions.

## Cloudflare backup pairing

Install with bash install-local.sh on Kharej first and Iran second. Generate a fresh code on Kharej. Provide a proxied Iran hostname for reverse tests and a separate proxied Kharej hostname for backup pairing. An empty Kharej hostname disables backup pairing. The code includes the selected origin port. Ensure that the provider firewall permits Cloudflare connections and the hostname points to this host. Existing pairing codes do not acquire a new origin automatically.

After direct TCP and callback network failures the client uses the authenticated Cloudflare control channel and tests Cloudflare routes only. Rejections are not retried. The additional HTTPS listener runs while the agent is up, including for maintenance. gRPC control requires port 443. Preserve CF-Connecting-IP and use the registered Iran IPv4. No real Cloudflare deployment was tested for this build.

## Shared reverse Cloudflare origin

Upgrade all Kharej hosts first, then Iran. Use the same proxied Iran hostname for each pairing and unique customer ports on Iran (for example 6001, 5050, 6036). Each pairing must have its own keys. Both reverse transports test 443, 8443, 2053, 2083, 2087 and 2096. The best successful transfer for each transport enters ranking. Cloudflare documents gRPC on 443 only. Other ports may fail depending on provider support and zone rules.

One temporary systemd service per occupied origin port (revlink-cf-2087.service for example) shares the HTTPS listener, Cloudflare ingress rules and hostname checks. Each tunnel retains its own inner TLS authentication. A non-secret route identifier in X-Revlink-Route selects the local Unix socket. Preserve this header through proxies. Older clients without it work only when their hostname and protocol identify one route. The helper exits about 10-15 seconds after the last route disconnects. Unrelated listeners are never stopped. Check provider ACLs and use journalctl -u revlink-cf-2087 if a probe fails.

## One installer for both roles

Run as root on either host. This includes the dashboard. Upgrades can briefly disconnect sessions as managed services restart one at a time. Back up /etc/revlink-v42 before upgrading.

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/Cafe33/revlink/main/install.sh)
```

## Menu

```bash
/opt/revlink-v42/revlink menu
```

Use this command even if you previously installed the separate panel. No separate dashboard installation is needed.

- Press **u** then Enter to update this host from GitHub. Confirm with **y** or press Enter to cancel. A working curl installation is required. Repeat separately on the other host.
- Press **n** to add a tunnel. With no saved role or mixed roles, select Kharej or Iran.
- On a Kharej host, **n** starts code generation. On Iran, **n** asks for the private code. Roles come from the saved tunnel records, including stopped tunnels.
- Press **r** on the dashboard to choose the role manually.
- On Kharej, **Peer** shows only the Cloudflare hostname or the Iran IP. Balancers show the first configured route, not live failover status.

## Manage customer TCP ports

Upgrade **Kharej first, then Iran** to 4.5.24 or later. Installation can interrupt sessions. Use the main dashboard on each host. Live edits require an active managed RV45 tunnel with saved pairing and a reachable maintenance channel. Legacy entries without saved pairing need to be paired again.

- **Remove** on Iran: open the tunnel by number, press **p**, choose **2**, select the port by its list number, review the new list and press **1**. Keep at least one port. Stop or delete the tunnel to close all ports.
- **Add or replace**: install 4.5.24 on both ends. On Iran use p for same-number changes. Kharej automatically accepts existing wildcard Xray TCP listeners identified by ss (except 22) and requests a runtime rule scoped to the paired Iran IPv4 on supported host firewalls. This delegates public exposure of those Xray services to the paired Iran operator. For other targets, on Kharej open the matching tunnel, press **p**, enter the complete list of extra approved destination ports (for example 6004,6005) and type **allow**. On Iran press **p** and choose **1** to add or **3** to replace. For replacement select the old port by number first. Enter the new TCP port and confirm with **1**. The target service must be running on the Kharej host. Only approve services intended for public access.
- Enter **-** in Kharej approvals to clear extra permissions. This does not disconnect active targets. To stop new connections remove the active port from Iran. Removing or replacing a port closes its active customer connections immediately and checks that Iran can bind the old port again. Other ports stay active.
- Edits use the authenticated control channel without restarting either unit. The effective port lists are public-ports.json on Iran and selected.json on Kharej. Startup arguments may still show the initial list. If the confirmation is lost, retry the same edit and verify both dashboards. Firewall updates are best effort and only RevLink-managed rules are released.

## Manual installation

### RevLink 4.5.24 on both servers

[Download revlink-main.zip](https://github.com/Cafe33/revlink/archive/refs/heads/main.zip) and upload it to `/root/` on each Linux server. Run as root with Bash, unzip, sha256sum and flock installed. The installer selects AMD64, ARM64 or ARMv7 automatically.

**Upgrading an existing installation?** Back up `/etc/revlink-v42` first. Replacing the tunnel binary can restart managed services one at a time and briefly interrupt active sessions.

```bash
( dir=$(mktemp -d) && unzip -q /root/revlink-main.zip -d "$dir" && cd "$dir/revlink-main" && bash install-local.sh )
```

If you already extracted the GitHub ZIP into /root/revlink-main, run:

```bash
cd /root/revlink-main && bash install-local.sh
```

 Reopen the menu with `/opt/revlink-v42/revlink menu`.

## Reverse Cloudflare
Upgrade both hosts before generating a new RV45 code. Enter Iran's public IP or DNS-only hostname on Kharej. The next optional field accepts a separate proxied hostname pointing to Iran. Enter skips it. The Iranian side still accepts a separate optional Kharej hostname for direct tests. Reverse WSS and gRPC are measured after regular routes and before the final retests. D and R identify the two Cloudflare directions. A working independent pairing path remains necessary.

## Host firewall
Run as root. Runtime rules on supported Linux hosts limit tunnel links to their peer and HTTPS origins to Cloudflare IPv4 networks. Public IPv4 TCP customer ports selected during new setup on Iran are opened after binding. Only choose services intended for public access. This can override local deny rules for these ports. Existing entries without the public port marker retain their customer firewall policy on upgrade. Recreating an entry or applying a new route creates a new entry. Outside backend customer ports do not need public access. Firewall tools supported include firewalld, iptables (also for UFW installations with iptables), and nftables inet filter input. Automatic rules are best effort. Check logs and provider ACLs. Restart the corresponding unit after external firewall reloads.

## Route selection
All successful routes appear in one continuous list. Direct routes come first, followed by Reverse and Cloudflare. Scores determine order within each section. The top three markers and the recommended route refer to the overall ranking. Enter the displayed ID for a single route, or use the IDs shown below the table for automatic balancing or custom priority. Scroll up in shorter terminals.

## Upgrade from 4.5.6 through 4.5.11
Extract this ZIP into a new directory. On each host run as root:

    sha256sum -c SHA256SUMS && bash install-local.sh

The dashboard uses /opt/revlink-v42/revlink menu. Existing revlink-v42 portal and bridge units and /etc/revlink-v42 metadata are reused in place. The installer restarts running managed services one at a time. Sessions may disconnect. A service that was stopped remains stopped. Keep a backup of /etc/revlink-v42 and your previous release. Run install-local.sh from that release to roll back. The separate Edge preview is left alone. Its settings are not imported. Avoid allocating its active ports twice.

For GitHub distribution publish the entire package together at the repository root before using install.sh. The online installer needs matching 4.5.24 files on main.

## New pair
1. On Kharej choose n then 1. Supply the actual public IPv4 of Iran or a DNS-only hostname resolving to it. The outbound source address must match. Copy the fresh private RV45 code securely. Do not post the code or key files. Old RV42 Cloudflare-only codes are for legacy connections and do not enable unified testing.
2. On Iran choose n then 2. Paste the code and enter your own proxied hostname without scheme, path or port. Enter an empty hostname to skip Cloudflare. Setup requires a working TCP control channel in at least one direction, independently of Cloudflare. If both directions fail, no route measurements can run.
3. Each available WSS port (443, 8443, 2053, 2083, 2087, 2096) is measured sequentially. Direct gRPC benchmarks use 443. Reverse gRPC also probes the other five ports experimentally. The client connects to the current Cloudflare IPv4 addresses of your hostname. Previous saved IP preferences only reorder matching DNS results. TLS validation remains enabled. The actual WebSocket upgrade and authenticated relay transfer must succeed. Each denied HTTP request ends that attempt. No customer payloads are replayed.
4. Per protocol the best successful port is selected by the harmonic mean of receive rates divided by (1 + (RTT + 2*jitter)/150), with times in ms. The overall top three are retested on their winning ports. The final route is your choice. Pick its ID or a compatible group, then enter the authenticated customer TCP ports. They will be exposed on Iran. Ensure the service listens on the foreign server local interface address or wildcard. Avoid unprotected admin services.
5. The full benchmark can consume multiple GiB and share bandwidth with live traffic. Occupied ports are skipped. If an old test portal occupies the preferred port, remove only that unused test through its own menu or use the remaining free ports.

## ICMP tunnel
ICMP + TLS is available in the benchmark and as `--transport icmp` for `portal`, `bridge`, `direct-server`, `direct-client` and managed agent routes. A KCP/TLS stream is carried inside IPv4 ICMP echo packets; it uses no TCP/UDP port (the port layout shows `-` for ICMP) and is not a Cloudflare mode. Both servers need root or `CAP_NET_RAW` to open raw ICMP sockets; a missing capability is reported as an ICMP permission error. Allow ICMP echo between the two servers on your host and provider firewalls (scoped list firewall management adds an echo-request rule from the Iran peer). Test basic ping in both directions first; networks that block or rate-limit ICMP will make this route fail.

## Origin and firewall
Set a proxied DNS record to your foreign server and enable WebSockets and gRPC as appropriate. For strict origin TLS, provision a valid certificate and private key at /etc/revlink-v42/cloudflare/HOST/cert.pem and key.pem. Protect the key. The built-in fallback certificate is self-signed. Keep your security policy intact.
For RV45, supported host firewall backends (firewalld, nft inet filter input, iptables) add scoped runtime rules during trials and on active listeners. Cloudflare origin rules allow only the bundled Cloudflare IPv4 prefixes. Cleanup removes the tracked rules on close. No provider firewall changes. Check the journal for firewall failures. Rules previously created by hand are not removed. Diagnostics: bash ports.sh your.hostname (HEAD only), bash test.sh --host your.hostname (TLS on 443 only). 
Tests include loopback transfers, simulated port scoring, firewall command mocks and HTTP errors. No live Cloudflare, Linux service management, provider ACL or phone test was conducted.

## Direct SSH :22
Use the same fresh pairing code with 4.6.0 on both hosts. Select SSH :22 in the route table for a standalone tunnel. The embedded server needs free TCP 22 on Kharej. Keep administrative sshd running. If occupied, choose another route. The benchmark uses 32 streams.

## Route controls
In the Linux terminal press s to skip or q to pick from completed tests. On Iran open an active tunnel and press w to test one route before confirming a switch.
