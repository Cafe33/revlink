# Cloudflare diagnostic (standalone)
Use only with your own proxied hostname pointing to the listening host. No installer or firewall changes. On each Linux host run sha256sum -c SHA256SUMS and chmod +x cfcheck-*. Substitute arm64 for amd64 when needed.

Direct: run ./cfcheck-amd64 origin foreign.example.com abroad, then ./cfcheck-amd64 direct foreign.example.com in Iran. Paste the fresh DE4- code there.
Reverse: run ./cfcheck-amd64 iran iran.example.com in Iran, then ./cfcheck-amd64 kharej iran.example.com abroad. Paste the fresh IR3- code abroad. Results appear in Iran.

Keep the listener running. Codes are private and temporary. Ctrl+C ends the listener. Attempts available HTTPS ports, 32 streams per transport, short bursts up to 32 MiB per direction per row. Partial failures are reported. This does not measure sustained throughput or fix HTTP 403.

Build from a disposable checkout at 29794ae. Copy check.patch to the checkout root and run:
    git apply --ignore-space-change --directory=src check.patch
    cd src
    go test -run '^TestUnifiedOriginRelay$' .
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o cfcheck-amd64 .
