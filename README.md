# RevLink 4.5.6

## پنل و انتخاب مسیر

- در داشبورد شمارهٔ تونل و Enter را بزنید. کلیدهای `n` برای ایجاد، `m` برای پایش و `c` برای منوی کلاسیک هستند.
- سه مسیر اول در کادر می‌مانند. با `n` و `p` صفحه را عوض کنید. با `d` دلایل خطا را ببینید.
- در صورت امکان ساخت بالانسر، شمارهٔ Custom order را انتخاب و دو یا سه شماره مثل `4,1,7` وارد کنید. ابتدا مسیر سالم با اولویت بالاتر برای اتصال جدید امتحان می‌شود. نشست باز به مسیر دیگر منتقل نمی‌شود.
- روی ایران، `a` اتصال TCP را از هر عضو دایرکت به پورت‌های تنظیم‌شده بررسی می‌کند. ممکن است سرویس مقصد این اتصال بدون داده را ثبت کند. نتیجهٔ OK تنها باز شدن اتصال TCP را نشان می‌دهد.
- روی ایران، `t` مسیرهای قابل آزمایش را دوباره می‌سنجد. تست‌ها از پهنای باند مشترک استفاده می‌کنند. هنگام تست، رابط فعال GRE یا IPIP حفظ می‌شود. تغییر مسیر پس از تأیید باعث اتصال دوبارهٔ کاربران می‌شود. ورودی قبلی ایران پس از موفقیت متوقف و غیرفعال می‌شود.
- برای تست مجدد بدون ورود کد، هر دو سمت را پیش از ساخت تونل RV45 به‌روز کنید. اطلاعات اتصال و کلید اختصاصی در فایل خصوصی retest.json ذخیره می‌شوند. پورت کنترل خارج برای درخواست‌های احراز هویت‌شدهٔ همان تونل در دسترس می‌ماند. این فایل و کد را منتشر نکنید. برای ورودی‌های قدیمی به یک جفت‌سازی تازه نیاز است. بعد از مهاجرت سرویس قبلی خارج را جداگانه بررسی کنید.
- اندازهٔ پنجرهٔ دریافت HTTP/2 افزایش یافته است. مصرف حافظه زیر بار ممکن است بیشتر شود. سرعت واقعی به مسیر، محدودیت شبکه و سرورها وابسته است.
- پیش‌نمایش با دادهٔ نمونه با دستور `/opt/revlink-v42/revlink panel-preview results` اجرا می‌شود.

## نصب و به‌روزرسانی

روی هر دو سرور، ابتدا خارج و بعد ایران، در ساعت کم‌ترافیک اجرا کنید.

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/Cafe33/revlink/main/install.sh)
```

برای نصب آفلاین از پوشهٔ استخراج‌شده `bash install-local.sh` را اجرا کنید. هر دو نصب‌کننده باینری و SHA-256 معماری میزبان را بررسی می‌کنند.

**ارتقا اتصال‌های فعال سرویس را موقتاً قطع می‌کند.** نصب‌کننده فقط سرویس‌های در حال اجرای `revlink-v42-{portal,bridge}-*` را که از مسیر استاندارد `/opt/revlink-v42/revlink` اجرا می‌شوند، یکی‌یکی ری‌استارت می‌کند. برای اعمال بهینه‌سازی‌ها نیازی به ساخت مجدد تونل یا تغییر پورت‌ها نیست. سرویس‌های متوقف‌شده و اجرای دستی خارج از این روند هستند. با اجرای دوباره، اگر فایل و پردازش‌ها به‌روز باشند، ری‌استارت انجام نمی‌شود.

اگر سرویس در بررسی اولیه بالا نیاید یا پردازش آن باینری جدید را اجرا نکند، نصب‌کننده تلاش می‌کند فایل قبلی را برگرداند و سرویس‌های تغییرکرده را مجدداً راه‌اندازی کند. این بررسی سلامت اتصال بین دو سرور را تضمین نمی‌کند. پس از نصب با کلید m یا گزینهٔ ۱۰ منوی کلاسیک وضعیت را بررسی کنید.

## دامنهٔ سرور ایران

در ساخت تونل روی خارج، در فیلد **Iran public IPv4 or DNS name** آدرس عمومی IPv4 یا نام دامنه مثل `ir.example.com` وارد کنید. از یک رکورد A عمومی یکتا، بدون پروکسی، بدون پورت و بدون مسیر استفاده کنید. دامنه باید به آی‌پی عمومی واقعی ایران اشاره کند. فقط سرور خارج نیاز به نگهداری این نام دارد. نقش این دامنه با SNI و آدرس پراکسی کلادفلر فرق دارد.

- سرویس خارج هر ۳۰ ثانیه DNS را می‌خواند. پس از دو پاسخ متوالی یکسان برای آدرس جدید، مسیرهای همان تونل از جمله ریورس و بالانسر را با آدرس جدید دوباره راه‌اندازی می‌کند. قوانین موقت تحت مدیریت برنامه هم با آدرس جدید ساخته می‌شوند. تغییر آدرس ممکن است اتصال‌های فعلی را قطع کند. مدت کش DNS به این زمان اضافه می‌شود.
- پاسخ‌های نامعتبر یا چند رکورد مختلف، تنظیم قبلی را تغییر نمی‌دهند. هنگام شروع مجدد سرویس، دو استعلام پشت سر هم انجام می‌شود. آی‌پی جدید باید به همان سرویس، کلیدها و پورت‌ها دسترسی داشته باشد. قوانین فایروال خارجی و انتقال تنظیمات به ماشین جدید خودکار نیستند.
- ارتقای تونل‌هایی که قبلاً با IP ساخته شده‌اند، آن‌ها را به دامنه تبدیل نمی‌کند. برای فعال‌کردن این ویژگی روی تونل قبلی، نام دامنه‌ای را که فعلاً به همان IP اشاره دارد در فایل `iran-host` پوشهٔ همان سرویس پورتال در `/etc/revlink-v42/` با دسترسی ۶۰۰ بنویسید و فقط آن سرویس را ری‌استارت کنید. این فایل روی ایران لازم نیست.

## منابع و سنجش

- بودجهٔ بافرهای بزرگ به حافظهٔ قابل مشاهده، فشار حافظه و بار پردازش وابسته است. مقدار صریح GOMEMLIMIT حفظ می‌شود. سقف اتصالات آمادهٔ ریورس مدیریت‌شده به تعداد پردازنده‌ها و بودجهٔ بافر وابسته است.
- در لینوکس خواندن TCP خام داده‌های موجود را یکجا دریافت می‌کند و پیش از انتظار برای خواندن بعدی، بافر را پس می‌دهد. پردازش TLS و فریم‌ها همچنان از مسیر خودشان انجام می‌شود. مسیر پرتراکم بالانسر می‌تواند ورودی جدید را به مسیر سالم بعدی واگذار کند.
- شمارنده‌های Resources در لاگ، مصرف پردازندهٔ فرایند را نسبت به حجم رله گزارش می‌کنند. شمارش حجم به‌صورت دسته‌ای است و در ترافیک کم ممکن است با تأخیر به‌روزرسانی شود.
- [گزارش تست محلی با WatTunnel و نسخهٔ قبلی](BENCHMARK-454.md)


## تغییرات ۴.۵.۳

- در ریورس مدیریت‌شده، تعداد اتصال‌های آماده با تقاضا بین ۸ تا ۴۸ تغییر می‌کند. سقف اتصال فعال هر مسیر همچنان ۵۱۲ است.
- بالانسر برای انتخاب مسیر تا ۸ ثانیه فرصت دارد. مسیرهای سالم اولویت دارند و اگر همه موقتاً ناموفق باشند، تعداد محدودی تلاش هم‌زمان برای بازیابی انجام می‌شود. اتصال برقرارشده هنگام خرابی مسیر به مسیر دیگری منتقل نمی‌شود.
- کلید m یا گزینهٔ ۱۰ منوی کلاسیک وضعیت زنده و شمارنده‌های سرویس را هر پنج ثانیه نمایش می‌دهد. بررسی پس‌زمینهٔ مسیرهای بالانسر از پورت مشتری استفاده نمی‌کند.
- نصب‌کننده سرویس‌های فعال را هنگام تغییر باینری به‌ترتیب ری‌استارت می‌کند. برای دیدن فهرست سرویس‌ها از دستور زیر استفاده کنید.

```bash
systemctl list-units 'revlink-v42-*' --type=service
```

Local test coverage includes 256 concurrent loopback sessions with two failed direct routes and a working reverse route. Clients connect in batches of eight, then exchange a second wave of data concurrently. This is not a WAN capacity rating.

## تغییرات ۴.۵.۲

- روی هر دو سرور به‌روزرسانی کنید. برای پورت‌های مستقل کد جدید RV45 بسازید. تونل‌های قبلی نقشهٔ پورت قبلی خود را نگه می‌دارند.
- هنگام ساخت تونل روی خارج، برنامه برای آی‌پی ایران و پورت جفت‌سازی و سپس برای پورت دایرکت در حال استفاده، قانون موقت فایروال می‌سازد. جدول پورت‌ها هنگام ساخت کد نمایش داده می‌شود. خطاهای فایروال را در لاگ سرویس بررسی کنید.
- حتی با وجود تونل فعال، آزمون کامل پیش‌فرض است و ممکن است سرعت کاربران را موقتاً کاهش دهد. بعد از پایان تست با کلید D میانگین دانلود و آپلود و در صورت وجود حداقل دو بازهٔ کافی، بیشترین و آخرین نرخ دانلود را ببینید. تست سرعت دستی گزینهٔ ۴ هنوز می‌تواند کل پهنای باند را مصرف کند.
- گزینهٔ ۹، پاسخ پینگ IPv4 همان سرور را تا تغییر بعدی یا راه‌اندازی مجدد عوض می‌کند. روی هر سرور جداگانه اجرا کنید.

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
3. تست‌ها از پهنای باند مشترک استفاده می‌کنند. برای یک دور کامل در حالت کامل حدود ۱۰ گیبی‌بایت به علاوه سربار در نظر بگیرید. سه مسیر برتر دوباره تست می‌شوند و با میانگین دو دور رتبه می‌گیرند. مسیر مردود در تکرار حذف می‌شود. کلید D جزئیات را نشان می‌دهد.
4. شماره مسیر یا Balancer را بزنید و پورت‌های سرویس را مانند 6001,6002 وارد کنید. سرویس مقصد روی آدرس محلی کارت شبکه خارج در دسترس باشد. پورت‌های انتخابی روی همه آدرس‌های IPv4 ایران گوش می‌دهند. پنل مدیریت را عمومی نکنید.

## Operations

- The installer selects Linux amd64, arm64 or armv7. It replaces /opt/revlink-v42/revlink. Use the same version on both sides and create a fresh code. The RV45 layout uses TCP B for pairing and separate link ports B+1 through B+16 for direct and B+17 through B+32 for reverse. UDP hopping takes three consecutive ports. The balancer uses the same ports as the tests.
- The Kharej agent attempts runtime rules only after binding. It uses the default firewalld zone, nftables inet filter input, or iptables INPUT (including compatible UFW hosts). It releases its entries on probe changes, pairing expiry, stop and removal. Check journalctl -u 'revlink-v42-*' for errors. Existing allow rules still apply. Reloading a firewall can remove runtime rules. Restrict Iran inbound reverse ports to the Kharej host. Provider firewalls, Cloudflare origin rules and GRE/IPIP encapsulation permissions are managed separately. Native inner TCP uses the peer tunnel address.
- Full-speed testing is the default even with existing tunnels. Use REVLINK_TEST=sustain /opt/revlink-v42/revlink menu for longer single-stream measurements (up to 6 seconds or 1 GiB per direction per probe, potentially over 80 GiB total). D displays receiver download peak and last complete windows of at least 0.5 s. Short transfers have no trend estimate. For a fresh RV45 code use REVLINK_TEST=light /opt/revlink-v42/revlink menu to force paced tests or REVLINK_TEST=full /opt/revlink-v42/revlink menu to measure capacity off peak. Light mode sends up to 128 KiB in each direction per probe at about 2 Mbps payload plus overhead. Only one menu route test runs at once per Linux host. Other traffic can still compete for resources.
- Direct REALITY candidates include play.google.com. Reverse candidates include www.digikala.com and myket.ir. The connection pool refills on demand. Large relay buffers remain budgeted. Performance depends on the network and workload.
- With a proxied hostname pointing to Kharej, WSS tries 443, 8443, 2053, 2083, 2087 and 2096 in order. gRPC requires 443 and HTTP/2. Allow appropriate Cloudflare origin traffic. For Full (strict) supply a valid origin cert.pem and key.pem in /etc/revlink-v42/cloudflare/<hostname>/ on Kharej. A self-signed fallback does not satisfy strict validation. Existing listeners are left alone. An edge policy denial can affect every port.
- REALITY compares three foreign names for Direct and three Iranian names for Reverse using tunnel measurements. See ranking.go for candidates. Gaming uses KCP over UDP for TCP customer traffic, with short queues and forward error correction. It does not expose a native UDP game port. RTT and jitter are samples, not guarantees.
- Balancer selects up to three compatible successful routes, with at most one native interface and one route per Cloudflare port. It tries them in order at connection setup. Failed attempts cool down for five seconds. New connections retry the preferred route after cooldown. Existing TCP sessions need to reconnect after disruption. If all routes fail, reconnect after cooldown. Ensure backup ports are reachable too.
- Use option 3 for status, 4 for speed, 5 for removing one managed service on each server. Use fresh pairing to replace a route. Do not share codes, keys or service state. Test on a separate pair before production.
- Run go test ./... and go build -trimpath -o revlink . from src with Go 1.27.5. A local UI simulation is available with revlink preview. Its numbers are examples. See THIRD-PARTY.txt for dependencies.
