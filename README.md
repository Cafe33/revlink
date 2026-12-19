# RevLink 4.5.0

## نصب روی هر دو سرور
برای لینوکس با systemd و حساب روت. ابتدا روی پورت آزاد آزمایش کنید. این نسخه از مسیر نصب و سرویس‌های نسخه‌های قبلی استفاده می‌کند. قبل از ارتقا یک کپی از باینری قبلی نگه دارید. نصاب سرویس‌های فعلی را ریستارت نمی‌کند. حذف همه شامل سرویس‌های مدیریت‌شده قدیمی هم می‌شود.

```bash
sha256sum -c SHA256SUMS && bash install-local.sh
/opt/revlink-v42/revlink version
/opt/revlink-v42/revlink menu
```

برای انتشار در Cafe33/revlink محتوای بسته را مستقیماً در ریشه شاخه main قرار دهید. بعد از انتشار فایل‌های باینری و نصاب مطابق همین نسخه می‌توانید از این دستور استفاده کنید.

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/Cafe33/revlink/main/install.sh)
```

1. خارج، گزینه ۱ و سپس ۱. آی‌پی عمومی ایران را وارد کنید. اگر خارج پشت NAT است متغیر REVLINK_PUBLIC_IP را با آی‌پی عمومی خارج تنظیم کنید. کد خصوصی ۳۰ دقیقه اعتبار دارد.
2. ایران، گزینه ۱ و سپس ۲. کد را وارد کنید و برای Cloudflare فقط نام دامنه را بنویسید یا Enter بزنید. اتصال اولیه از ایران انجام می‌شود و در صورت شکست اتصال TCP، برنامه منتظر تماس خارج می‌ماند. یک جهت باید قابل دسترسی باشد. آی‌پی مبدأ باید با کد بخواند.
3. تست‌ها از پهنای باند مشترک استفاده می‌کنند. برای یک دور کامل حدود ۱۰ گیبی‌بایت به علاوه سربار در نظر بگیرید. سه مسیر برتر دوباره تست می‌شوند و با میانگین دو دور رتبه می‌گیرند. مسیر مردود در تکرار حذف می‌شود. کلید D جزئیات را نشان می‌دهد.
4. شماره مسیر یا Balancer را بزنید و پورت‌های سرویس را مانند 6001,6002 وارد کنید. سرویس مقصد روی آدرس محلی کارت شبکه خارج در دسترس باشد. پورت‌های انتخابی روی همه آدرس‌های IPv4 ایران گوش می‌دهند. پنل مدیریت را عمومی نکنید.

## Operations

- The installer selects Linux amd64, arm64 or armv7. It replaces /opt/revlink-v42/revlink. Use the same version on both sides and create a fresh code. No firewall rules are added. Permit the displayed pairing and transport ports between the two peers as needed. The random five-digit base B reserves B through B+11. Pairing uses TCP B. Data starts at B+1, B+5 and B+9 for balancer slots. Hopping can use two additional UDP ports per slot. Native GRE/IPIP needs kernel and provider support.
- With a proxied hostname pointing to Kharej, WSS tries 443, 8443, 2053, 2083, 2087 and 2096 in order. gRPC requires 443 and HTTP/2. Allow appropriate Cloudflare origin traffic. For Full (strict) supply a valid origin cert.pem and key.pem in /etc/revlink-v42/cloudflare/<hostname>/ on Kharej. A self-signed fallback does not satisfy strict validation. Existing listeners are left alone. An edge policy denial can affect every port.
- REALITY compares three foreign names for Direct and three Iranian names for Reverse using tunnel measurements. See ranking.go for candidates. Gaming uses KCP over UDP for TCP customer traffic, with short queues and forward error correction. It does not expose a native UDP game port. RTT and jitter are samples, not guarantees.
- Balancer selects up to three compatible successful routes, with at most one native interface and one route per Cloudflare port. It tries them in order at connection setup. Failed attempts cool down for five seconds. New connections retry the preferred route after cooldown. Existing TCP sessions need to reconnect after disruption. If all routes fail, reconnect after cooldown. Ensure backup ports are reachable too.
- Use option 3 for status, 4 for speed, 5 for removing one managed service on each server. Use fresh pairing to replace a route. Do not share codes, keys or service state. Test on a separate pair before production.
- Run go test ./... and go build -trimpath -o revlink . from src with Go 1.27.5. A local UI simulation is available with revlink preview. Its numbers are examples. See THIRD-PARTY.txt for dependencies.
