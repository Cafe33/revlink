RevLink v4.6.2-exp9 (experimental; stage only)

پینگ ICMP یا اتصال مستقیم بین دو سرور دیگر برای هماهنگی اولیه اجباری نیست.
ابتدا اتصال مستقیم (حداکثر ۴ ثانیه) و سپس TCP callback (حداکثر ۶ ثانیه)
آزمایش می‌شوند. اگر هر دو به دلیل مشکل شبکه ناموفق باشند، از دامنه CDN ایران
و WebSocket استفاده می‌شود. پورت‌های HTTPS به صورت خودکار بررسی می‌شوند.
سرور خارج باید بتواند به CDN و CDN باید بتواند به سرور ایران دسترسی داشته باشد.
گواهی TLS داخلی و کلید خصوصی pairing و کلید تمدید برای فرمان‌ها ضروری هستند.
مسیر کنترل و مسیر دیتا جدا هستند. exp8 برای تست سریع WSS آروان نیز حفظ شده.
تست محلی فرمان‌های واقعی RPC روی WSS با TLS داخلی و رد کلید اشتباه موفق است.
تست واقعی WAN و systemd اشتراکی روی سرور کاربر هنوز انجام نشده.

نصب آزمایشی جدا روی هر دو سمت، بدون ریستارت خدمات قبلی:
cd /root && unzip -o revlink-exp9-test.zip -d revlink-exp9-test && cd revlink-exp9-test && bash stage-test.sh && /opt/revlink-v42/revlink-exp9 menu

در خارج حتماً با منوی exp9 کد جدید بسازید و دامنه CDN ایران را وارد کنید.
در ایران، کد تازه را به منوی exp9 بدهید و گزینه ۴ CDN only را انتخاب کنید.
پیام Paired via Iran CDN WSS نشان‌دهنده موفقیت کانال کنترلی است؛
برقراری تانل نیز باید با نتیجه واقعی تست و فعال‌سازی تأیید شود.
اگر هیچ مسیری حتی از CDN برقرار نباشد، ساخت تانل ممکن نیست.

## Download
[Experimental release ZIP](https://github.com/Cafe33/revlink/releases/tag/v4.6.2-exp9)
The experimental branch and release do not replace main or restart old services.
Do not use the in-menu main updater when testing this version.
