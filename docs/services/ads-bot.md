# ads-bot

## این سرویس چیست
پیچیده‌ترین سرویس اقتصادی پلتفرم — دو سیستم مستقل در یک ربات: (۱) تبلیغات کلاسیک CPJ (پرداخت به‌ازای عضو)، و (۲) مدل جدیدتر و پیچیده‌تر «اجاره‌ی قفل کانال روی ربات‌های رایگان پلتفرم» با تسویه‌ی سه‌طرفه‌ی escrow.

## مسئولیت‌ها
- **مدل اجاره‌ی قفل** (`internal/tgbot/lockrental.go`): خریدار بودجه/پاداش‌هرعضو تعیین می‌کند → تأیید فقط توسط ادمین اصلی پلتفرم → بودجه فوری کسر می‌شود → چند ربات رایگان پلتفرم به کمپین وصل می‌شوند → خریدار آن‌ها را در کانال خودش ادمین می‌کند → با عضویت واقعی کاربران (تشخیص از `member-bot` از طریق رویداد `membership.joined`)، پاداش عضو و سهم owner ربات رایگان «رزرو» می‌شود، نه فوری پرداخت — یک تأخیر ۲۴ ساعته‌ی ضدتقلب (`RewardSettlementDelay`) با timestamp سمت سرور اعمال می‌شود؛ اگر `fraud-engine` قبل از سررسید تقلب تشخیص دهد، پاداش لغو و بودجه به کمپین برمی‌گردد.
- **مدل CPJ کلاسیک**: کمپین ساده‌تر، تبلیغ‌دهنده/publisher، `Impression`.
- مدیریت کانال (`ChannelCategory`, `AdChannel`) با نیاز به تأیید ادمین قبل از ورود به استخر تبلیغاتی.
- اتصال به `fraudclient` برای گرفتن ضریب اعتماد قبل از پرداخت پاداش.

## ارتباطات
- NATS: publish `campaign.revenue.generated` (مصرف‌کننده: `community-service`)، `earning.created`؛ subscribe `membership.joined`, `fraud.detected`, `freebot.created`؛ responder `ads.confirm_channel_admin`.
- یکی از سه سرویس مرکزی مورد اعتماد `botpay` (`service_id="ads-bot"`، کلید از `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)`).
- PostgreSQL: `LockRentalCampaign`, `FreeBotSlot`, `RentalJoinReward`, `FreeBotOwnerReward` (idempotency با `uniqueIndex` واقعی روی DB، نه فقط منطق اپلیکیشن).

## ایرادها و نکات
- **بحرانی، رفع شد (۲۰۲۶-۰۷-۰۲)**: `deleteCampaign`/`pauseCampaign` در `internal/tgbot/campaign.go` هیچ چک مالکیت نداشتند و بودجه‌ی باقی‌مانده را همیشه به کیف‌پول **فرستنده‌ی callback** (نه مالک واقعی کمپین) برمی‌گرداندند — یعنی هر کاربری با دانستن UUID یک کمپین می‌توانست کمپین رقیب را حذف و بودجه‌اش را بدزدد. رفع شد: هر دو تابع حالا `camp.PublisherID` را با پابلیشر واقعی فراخوان مقایسه می‌کنند، و بازپرداخت همیشه به `camp.PublisherID` می‌رود.
- **رفع شد**: `verify_ch`/`reject_ch` هیچ چک ادمین نداشتند — هر کاربری می‌توانست کانال دلخواه خودش را (بدون بررسی کیفیت) verified کند یا کانال رقیب را غیرفعال کند. رفع شد با `isAdmin(c)`.
- **تأیید شد، بدون مشکل**: چک ادمین اصلی روی `approve`/`reject`/`rent_approve`/`rent_reject` (مقایسه‌ی مستقیم `c.Sender().ID` با `h.ownerID` از env، نه یک فلگ قابل‌تغییر در DB) از قبل درست بود — دقیقاً همان چیزی که CLAUDE.md ادعا می‌کند قبلاً رفع شده. تأخیر ۲۴ ساعته‌ی ضدتقلب هم با timestamp واقعی DB اعمال می‌شود، نه یک ادعای سمت کلاینت. idempotency پاداش‌ها با `uniqueIndex` واقعی دیتابیس تضمین شده — این‌ها از پیش محکم بودند.
- **باقی‌مانده، low severity (بخشی از ضعف عمومی NATS)**: subject های `membership.joined` و `ads.confirm_channel_admin` هیچ احراز هویت سرویس ندارند؛ کسی با دسترسی NATS می‌تواند عضویت جعلی یا تأیید-ادمین-کانال جعلی بفرستد و روند رزرو پاداش را شروع کند (هرچند تأخیر ۲۴ ساعته و چک fraud-engine همچنان لایه‌ی دفاعی هستند).
