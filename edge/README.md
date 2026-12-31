# edge (`edged`)

دو حالت دارد (`TLS_MODE`): `direct` (پیش‌فرض، آن‌چه در «چه می‌کند» آمده) و `tunnel` — تنها
آدرسِ عمومی یک **سرورِ لبهٔ جدا** (`edgenode`) است و edgedِ سرورِ اصلی هیچ پورتی باز نمی‌کند
(بخشِ «سرورِ لبهٔ جدا»؛ `SPEC-FLEET.md`). production همین است.

لبهٔ عمومیِ HTTPS پلتفرم: روی ۸۰ و ۴۴۳ گوش می‌دهد، TLS را تمام می‌کند و هر درخواست را
به پورتِ عمومیِ همان instance (`PRODUCT_PUBLIC_ADDR`، مثلاً `http://inst-<hash>:8082`)
می‌رساند. گواهی فقط وقتی گرفته می‌شود که creator بگوید آن host مجاز است
(`svc.v1.creator.edge.allow`) و مسیر را هم از creator می‌پرسد
(`svc.v1.creator.edge.route`). قرارداد: `platform-contracts/creator/v1`. طراحی و دلیل‌ها:
[`DESIGN.md`](DESIGN.md). پنل هرگز از این سرویس سرو نمی‌شود و edged به پورتِ پنل (`:8081`)
وصل نمی‌شود.

## چه می‌کند

- **گواهیِ دامنهٔ مشتری:** [CertMagic](https://github.com/caddyserver/certmagic) با On-Demand TLS.
  هر نامِ تازه از creator پرسیده می‌شود (مهلت ۳ ثانیه)؛ جوابِ «بله» ۵ دقیقه و «نه» ۳۰ ثانیه
  نگه داشته می‌شود. هر خطا یعنی «نه». بدونِ «بله»ی صریح هیچ گواهی‌ای گرفته نمی‌شود.
- **زیردامنه‌های پیش‌فرض:** یک گواهیِ wildcard برای `*.BOTS_DOMAIN` با چالشِ DNS-01 روی
  Cloudflare، که از همان اول (بدونِ منتظرماندن برای اولین درخواست) مدیریت می‌شود. این hostها
  هرگز on-demand نمی‌شوند. نامِ دو سطح پایین‌تر (`a.b.BOTS_DOMAIN`) را wildcard نمی‌پوشاند و رد
  می‌شود.
- **مسیریابی:** Host (کوچک‌شده، بدونِ پورت) ← `edge.route` (cache: ۳۰ ثانیه، و ۵ ثانیه برای
  «پیدا نشد»؛ یک پرسش در هر لحظه برای هر host). پیدا نشد ← ۴۰۴؛ خطای creator ← ۵۰۲.
  فقط `http://` پذیرفته می‌شود.
- **هدرها:** `X-Forwarded-*`، `Forwarded` و `X-Real-IP`ِ ورودی پاک و از نو ساخته می‌شوند
  (RFC 7239 §8.1). `X-Platform-Instance` و `X-Platform-Canonical` برای محصول اضافه می‌شود.
  هدرِ امنیتی فقط روی صفحه‌های خودِ edge (۴۰۴/۵۰۲) است؛ پاسخِ محصول دست نمی‌خورد. HSTS
  و preload نداریم.
- **WebSocket** و بدنهٔ بزرگ: upgrade عبور می‌کند؛ بدنه با `MAX_BODY_BYTES` محدود است (۴۱۳).
- **پورت ۸۰:** چالشِ HTTP-01 و بقیه ← ریدایرکتِ دائمی به https.

## DNS که اپراتور می‌گذارد (حالتِ `direct`)

| رکورد | مقدار |
|---|---|
| `*.BOTS_DOMAIN` | A (و AAAA) به IPِ edge |
| `edge.BOTS_DOMAIN` | A به IPِ edge (هدفِ CNAMEِ مشتری‌ها) |

`BOTS_DOMAIN` باید یک دامنهٔ ثبت‌شدهٔ **جدا** از دامنهٔ پنل باشد (DESIGN §۷).

## توکنِ Cloudflare (فقط `direct`)

`CLOUDFLARE_API_TOKEN` یک **API Token** (نه Global API Key) با دسترسیِ `Zone → DNS → Edit`
فقط روی zoneِ `BOTS_DOMAIN` است (DESIGN §۱۲). اگر Cloudflare برای پیداکردنِ zone به
`Zone → Zone → Read` هم نیاز داشت، همان را روی همان zone اضافه کنید. توکن راز است: فقط از env
یا secret، هرگز در لاگ یا تصویر.

## سرورِ لبهٔ جدا (`TLS_MODE=tunnel`)

```
مشتری ──HTTPS──▶ edgenode (سرورِ لبه) ══تونلِ WireGuard══ edged (سرورِ اصلی) ──▶ inst-<hash>:8082
                    TLS، فقط SUB            ◀── سرورِ اصلی وصل می‌شود
```

- **سرورِ اصلی:** `edged` هیچ پورتی منتشر نمی‌کند و به هر لبه **خودش** وصل می‌شود (UDP).
- **سرورِ لبه:** یک برنامه (`edgenode`) در یک container؛ هیچ رازِ پلتفرم ندارد و هیچ تنظیمی
  نمی‌گوید سرورِ اصلی کجاست. فقط کلیدِ **عمومیِ** سرورِ اصلی را دارد.
- **فقط اشتراک و پنل مشتری VPN:** فهرست بسته در `internal/proxy/subonly.go`:
  `GET`/`HEAD` بدونِ بدنه روی `/s/{token}` (و `/feed` و `/logo`)، فایل‌های `/app/` و خواندن‌های
  `/app/api/`؛ و `POST`های نام‌برده‌شدهٔ `/app/api/` با بدنهٔ حداکثر ۶۴ کیلوبایت (فقط رسید: ۶ مگابایت،
  با ۲ دقیقه مهلتِ ارسال). بدنهٔ بی‌طول و هر چیزِ دیگر ۴۰۴؛ مسیرِ مدیریت هیچ‌وقت در فهرست نیست.
  خودِ edged هم همین را جدا اجرا می‌کند. مسیرهای پرداخت هم در همین فهرست‌اند (بخشِ «پیام‌های پرداخت»).
- **سقفِ نرخ** برای هر مشتری کارِ صفحهٔ اشتراکِ `vpnd` است (۲ در ثانیه، burst ۴۰؛ نشانیِ
  ناشناخته ۰٫۲ در ثانیه، burst ۸) روی IPای که edgenode می‌فرستد.
- **نام‌های تصادفی:** edgenode نامی را که زیرِ دامنهٔ پایه نمی‌تواند slug باشد خودش رد می‌کند،
  «نه» را ۳۰ ثانیه نگه می‌دارد (تا ۴۰۹۶ نام) و پرسش‌های تازه را محدود می‌کند: هر مشتری (IPv4
  یا `/64`) ۲۰تا و بعد ۱ در ثانیه، و در کل ۱۰۰تا و بعد ۱۰ در ثانیه. حمله از IPهای زیاد
  می‌تواند صدورِ گواهیِ **تازه** را کند کند، نه گواهی‌های موجود را.
- **گواهی** on-demand در edgenode؛ اجازه (`ask`) و ذخیره‌گاهِ مشترکِ گواهی از داخلِ تونل از
  edged می‌آید. گواهیِ wildcard و توکنِ Cloudflare لازم نیست؛ سقفِ Let's Encrypt **۵۰ گواهی در
  هفته برای هر دامنهٔ ثبت‌شده** است و زیردامنه‌ها در CT logها دیده می‌شوند.
- چه محصولی آدرس می‌گیرد: `DOMAIN_PRODUCTS` در creator (پیش‌فرض `vpn`).

### نصب

۱. imageها: `devstack/release/platform.sh <name> edged edgenode creatord paneld`.
۲. سرورِ اصلی، کنارِ `docker-compose.yml`:
   - `deploy/compose.edge.yml` را بگذارید و به `COMPOSE_FILE` اضافه کنید.
   - `install -d -m 700 -o 65532 -g 65532 edged-data`
   - مهاجرت‌های `0035` تا `0037` را اعمال و نقش‌های NATS را دوباره بسازید.
   - در `.env` (فقط بارِ اول خوانده می‌شود): `BOTS_DOMAIN`، `EDGE_IMAGE` (شناسهٔ `sha256:…`، بند ۳)،
     `EDGE_ACME_EMAIL`. در `vpn.env`: `VPN_SUBPAGE=1`. `DOMAIN_SALT` عوض نشود.
۳. imageِ `edgenode` را روی سرورِ لبه ببرید (`docker save … | ssh … docker load`)؛ دستورِ
   پنل هنوز راهی برای دانلودِ image ندارد و اگر نباشد با خطا می‌ایستد. `docker load` digestِ
   registry را نگه نمی‌دارد، پس در تنظیماتِ صفحه **شناسهٔ image** را بگذارید
   (`docker image inspect -f '{{.Id}}' …` ← `sha256:…`).
۴. پنل ← «سرورهای لبه» ← افزودن (نام و IP). دستورِ تک‌خطی را روی Ubuntu 24.04 اجرا کنید و
   کدی را که چاپ می‌کند در همان صفحه بگذارید. edged خودش وصل می‌شود؛ ری‌استارت لازم نیست.
۵. رکوردهایی که صفحه با «باید باشد» نشان می‌دهد، همه **DNS only** و همه به IPِ **لبه**.

رکوردِ نام‌داری که زیرِ همین دامنه به سرورِ اصلی اشاره کند IPِ اصلی را به هر کسی می‌گوید.

## اولین سرور لبه (برای اپراتور)

پیش‌نیاز: یک انتشارِ آمادهٔ سرورِ اصلی با `devstack/release/platform.sh <نام> creatord paneld monitord edged`
(`agentd` و `tgproxy` فقط برای «درخواست از سرور لبه» لازم‌اند)؛ و یک سرورِ Ubuntu 24.04 با ورودِ root
با SSH. این صفحه کلیدِ «درخواست از سرور لبه» را روشن نمی‌کند (بخشِ بعدی).

دستورها را روی کامپیوترِ خودتان، از ریشهٔ مخزن، اجرا کنید:

```sh
export EDGE_IP=203.0.113.10        # IP سرور لبه
export REL=edge1                   # نام این انتشار
export MAIN=/workspace/.claude-ssh-tools/ssh_178104250252.sh   # سرور اصلی
```

### ۱. edged روی سرورِ اصلی (فقط بارِ اول)

```sh
export MAINREL=rel32p              # نام انتشار سرورِ اصلی که edged در آن است
$MAIN 'cd /opt/creatorbot && cp -a .env .env.before-edge && install -d -m 700 -o 65532 -g 65532 edged-data && test -s nats-auth/env/edge.env && echo ok'
$MAIN 'cat > /opt/creatorbot/compose.edge.yml' < edge/deploy/compose.edge.yml
$MAIN "cd /opt/creatorbot && { grep -q compose.edge.yml .env || sed -i 's|^COMPOSE_FILE=.*|&:compose.edge.yml|' .env; } && docker compose config -q && echo ok"
devstack/release/platform-publish.sh $MAINREL ship
devstack/release/platform-publish.sh $MAINREL rehearse
devstack/release/platform-publish.sh $MAINREL --confirm publish-$MAINREL
```

اگر `ok`ِ اول نیامد، نقش‌های NATS (`natsauth gen`) هنوز ساخته نشده‌اند. بررسی:
`$MAIN 'docker ps --filter name=cb-edged; docker logs --tail 20 cb-edged'` باید `Up` و خطِ
`tunnel public key` را نشان دهد، بدونِ `ERROR`.

### ۲. ساختن و بردنِ imageِ لبه

```sh
devstack/release/platform.sh $REL edgenode
ssh root@$EDGE_IP 'command -v docker >/dev/null || curl -fsSL https://get.docker.com | sh'
docker save creatorbot/edgenode:$REL | gzip | ssh root@$EDGE_IP 'gunzip | docker load'
ssh root@$EDGE_IP "docker image inspect -f '{{.Id}}' creatorbot/edgenode:$REL"
```

بررسی: دستورِ آخر یک `sha256:…` چاپ می‌کند. همین را نگه دارید.

### ۳. افزودن در پنل

1. پنل ← «سرورهای لبه» ← تنظیمات: **image** = همان `sha256:…`، و ایمیلِ ACME.
2. «افزودن»: نام و `EDGE_IP`.
3. دستورِ نشان‌داده‌شده را کپی و روی سرورِ لبه (`ssh -t root@$EDGE_IP`) اجرا کنید. docker و
   فایروال (فقط SSH، ۸۰، ۴۴۳ و UDP ۴۴۳) را تنظیم می‌کند و **کدِ اتصال** چاپ می‌کند.
4. کد را در پنل بگذارید.

بررسی: روی لبه `docker ps` باید `cb-edgenode` را `Up` نشان دهد؛ در پنل ظرفِ یک دقیقه وضعیت «متصل»
و نسخه و زمانِ رفت‌وبرگشت دیده می‌شود. اگر «پاسخ نمی‌دهد» ماند: UDP ۴۴۳ در فایروالِ شرکتِ سرور
باز است؟ `docker logs --tail 30 cb-edgenode` و روی سرورِ اصلی `docker logs --tail 30 cb-edged`.

اگر 3x-ui هم روی همین سرور است: پورت‌های آن را پیش از گام ۳ در `ufw` باز کنید، و چون تمدیدِ گواهیِ IPِ آن
پورت ۸۰ را می‌خواهد، `edge/deploy/yield-port80.sh` را در `/usr/local/sbin/edgenode-yield-port80` بگذارید و سطرِ
cronِ داخلِ همان فایل را بسازید. لبه فقط هنگامِ تمدید، حداکثر دو و نیم دقیقه، کنار می‌رود.

### ۴. DNS

رکوردهای بخشِ «رکوردها»ی همان صفحه را بسازید: همه **DNS only** (ابرِ خاکستری)، همه به IPِ لبه؛ رکوردی
زیرِ همین دامنه نباید به سرورِ اصلی اشاره کند.

بررسی: `dig +short edge.<دامنه>` و `dig +short abc123.<دامنه>` فقط `EDGE_IP` بدهند و صفحه همه را
درست نشان دهد. بعد «دامنه‌ها» را روشن کنید و صفحهٔ اشتراکِ یک ربات را روی آدرسِ تازه‌اش باز کنید.

### برگشت

1. در صفحه: کلیدِ «درخواست از سرور لبه» (اگر روشن است) و «دامنه‌ها» خاموش؛ لبه «تخلیه» و بعد «حذف».
2. روی لبه: `docker rm -f cb-edgenode` (کلیدِ تونلش در `/var/lib/edgenode` می‌ماند).
3. روی سرورِ اصلی:
   `$MAIN "cd /opt/creatorbot && docker compose stop edged && docker compose rm -f edged && sed -i 's|:compose.edge.yml||' .env && docker compose config -q"`
   اگر `compose.$MAINREL-edged.yml` هم در `COMPOSE_FILE` هست، پیش از آن برش دارید:
   `$MAIN "cd /opt/creatorbot && sed -i 's|:compose.$MAINREL-edged.yml||' .env"`
   `edged-data` را نگه دارید: کلیدِ تونلِ سرورِ اصلی و گواهی‌ها آن‌جاست.
4. رکوردهای DNSِ لبه را حذف کنید.

### لبهٔ دوم

همان گام‌های ۲ و ۳ با IPِ دیگر، و افزودنِ IPِ آن کنارِ قبلی در رکوردهای `edge.` و `*.` (و رکوردِ
`e2.` خودش). وقتی لبه‌ای جواب ندهد monitord خبر می‌دهد و می‌گوید کدام آدرس را از کدام رکورد بردارید؛
ربات‌های متصل به آن بعد از ۱۰ دقیقه به لبهٔ دیگر می‌روند و صاحبشان آدرسِ تازه را می‌گیرد.

## پیام‌های پرداخت (`SPEC-PAYMENT-INBOX.md`)

مسیرها (فهرستِ بسته، `internal/proxy/payroutes.go`): `GET|POST /pay/r/{token}`، `POST /pay/h/{kind}/{id}`،
`POST /pay/deposit/{id}`، `GET /pay/cb/{id}`. query تا ۲ و بدنه تا ۶۴ کیلوبایت، با یا بی‌طولِ اعلام‌شده.

- راهِ عادی مستقیم است و جوابِ خودِ ربات به درگاه می‌رسد.
- اگر سرورِ اصلی یا ربات جواب ندهد (قطعِ اتصال، ۲۰ ثانیه، ۵۰۲/۵۰۳/۵۰۴، یا ۴۰۴ای که از خودِ ربات نیست)،
  edgenode پیام را روی دیسکِ خودش (`/state/inbox`، رمزشده با کلیدِ همین لبه، ۰۶۰۰) می‌نویسد و بعد
  به webhook و پیامک ۲۰۰ و به پرداخت‌کننده صفحهٔ «بررسی می‌شود» می‌دهد. اگر نتواند بنویسد: ۵۰۳.
- دوباره می‌فرستد: ۵ و ۱۵ ثانیه، ۱ و ۵ دقیقه، بعد هر ۱۰ دقیقه تا ۷۲ ساعت؛ برای هر آدرس قدیمی‌ترین
  اول، یکی در ثانیه. فقط با ۲xx، ۳xx یا ۴۰۰/۴۰۱/۴۰۳/۴۰۴/۴۱۰/۴۱۳ِ **خودِ ربات** پاک می‌شود.
- همان متد، مسیر، query و بایت‌های بدنه، و فقط هدرهای امضا (و دو هدرِ `X-Rialit-Event`/`X-Rialit-Delivery`)؛ به‌علاوهٔ `X-Edge-Received-At`.
- سقف: ۵۰ پیامِ ذخیره‌شده در دقیقه برای هر آدرس، ۲۰۰ مگابایت در کل، فقط برای آدرسی که سرورِ اصلی تأییدش
  کرده. لبه هیچ‌وقت امضا را بررسی نمی‌کند. لاگ فقط آدرس، نوع و تعداد دارد.
- شمارش‌ها روی کارتِ هر لبه در پنل است؛ monitord برای انتظارِ بیش از ۱۵ دقیقه، رهاشدن و ذخیره‌نشدن
  خبر می‌دهد.

**گواهی‌ها در قطعیِ سرورِ اصلی:** گواهی‌ها روی سرورِ اصلی‌اند و لبه آن‌ها را فقط در حافظه دارد (کلیدها روی
دیسکِ لبه نوشته نمی‌شوند). edgenode گواهی‌های **موجودِ** آدرس‌های تأییدشده را هنگامِ روشن‌شدن و بعد هر ۶
ساعت (۴ تا هم‌زمان، حداکثر ۴۰۹۶ آدرس) بارگذاری می‌کند و هیچ گواهیِ تازه‌ای درخواست نمی‌کند؛ پس آدرسی که
مدتی درخواستی نداشته هم در قطعی پاسخ می‌دهد.

بلافاصله بعد از همین به‌روزرسانی، فهرستِ آدرس‌های تأییدشده خالی است و هر آدرس با اولین درخواستش شناخته می‌شود.

**آنچه پوشش نمی‌دهد:** ری‌استارتِ لبه هنگامی که سرورِ اصلی قطع است: تا برگشتنِ آن هیچ گواهی‌ای در حافظه
نیست، دست‌دادنِ TLS انجام نمی‌شود و درگاه خودش باید دوباره بفرستد. آدرسی هم که لبه هنوز یک‌بار ندیده
(تأیید نشده) بارگذاری نمی‌شود.

### به‌روزرسانیِ لبهٔ در حالِ کار

فقط containerِ `cb-edgenode` عوض می‌شود. 3x-ui، پروکسیِ مانهوا (`manhwa-proxy`)، فایروال و cronها دست
نمی‌خورند. مهاجرت و تغییرِ نقشِ NATS لازم نیست. نسخهٔ قدیمی و تازهٔ دو طرف با هم مثلِ قبل کار می‌کنند؛
مسیرهای `/pay` فقط وقتی **هر دو** تازه باشند باز می‌شوند، پس هر دو را پیش از دادنِ این آدرس‌ها به درگاه
به‌روز کنید.

۱. سرورِ اصلی: انتشارِ `creatord paneld monitord edged` با `devstack/release/` (مثلِ همیشه).
۲. imageِ لبه (از ریشهٔ مخزن):

```sh
export EDGE_IP=... REL=...
devstack/release/platform.sh $REL edgenode
docker save creatorbot/edgenode:$REL | gzip | ssh root@$EDGE_IP 'gunzip | docker load'
```

۳. روی لبه (`ssh -t root@$EDGE_IP`)، اول وضعِ فعلی را نگه دارید و ببینید پورت‌ها همین‌ها باشند
(`80`، `443/tcp`، `443/udp`):

```sh
docker port cb-edgenode
docker inspect -f '{{.Image}}' cb-edgenode > /root/edgenode.previous-image
docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' cb-edgenode \
  | grep -E '^(MAIN_PUBLIC_KEY|ACME_EMAIL|TUNNEL_PORT)=' > /root/edgenode.env
cat /root/edgenode.env          # سه سطر
```

۴. عوض‌کردن (چند ثانیه قطعی؛ `REL` را بنویسید):

```sh
run_edge() {
  docker rm -f cb-edgenode
  docker run -d --name cb-edgenode --restart unless-stopped --read-only --cap-drop ALL \
    --security-opt no-new-privileges --memory 256m --log-opt max-size=10m --log-opt max-file=3 \
    --env-file /root/edgenode.env -v /var/lib/edgenode:/state \
    -p 80:8080 -p 443:8443 -p 443:443/udp "$1"
}
run_edge creatorbot/edgenode:REL
docker logs --tail 5 cb-edgenode      # edgenode listening، بدونِ ERROR
docker ps --format '{{.Names}} {{.Status}}'   # manhwa-proxy هم Up بماند
```

۵. در پنل: لبه «متصل» و روی کارتش «پیام پرداخت منتظر: ۰». در تنظیماتِ صفحه **image** را به
`docker image inspect -f '{{.Id}}' creatorbot/edgenode:REL` تغییر دهید تا دستورِ نصبِ پنل هم همین باشد.

**برگشت:** همان تابعِ `run_edge` با `run_edge "$(cat /root/edgenode.previous-image)"`. نسخهٔ قدیمی مسیرهای
`/pay` را ۴۰۴ می‌دهد؛ پیام‌های منتظر در `/var/lib/edgenode/inbox` می‌مانند و با برگشتن به نسخهٔ تازه فرستاده
می‌شوند (بعد از ۷۲ ساعت رها). سرورِ اصلی: برگشتِ معمولِ انتشار.

## لبهٔ نفوذشده و بازیابیِ گواهی‌ها

لبه می‌تواند ذخیره‌گاهِ مشترکِ گواهی را بخواند، بازنویسی و پاک کند. edged هر تغییر را با نامِ
لبه و کلید (بدونِ محتوا) لاگ می‌کند (`an edge changed the certificate storage`) و مقدارِ قبلی را
در `edged-data/history/<کلید>~<yyyymmdd>` نگه می‌دارد (اولین مقدارِ قبلیِ هر روز، تا ۷ روز برای
هر کلید). سقف‌ها: ۲۰٬۰۰۰ کلید، ۲۵۶ مگابایت، و ۵۱۲ مگابایت تاریخچه؛ وقتی پر شود تغییر رد
می‌شود.

بازیابی:

۱. لبه را در پنل حذف کنید (تونل بسته می‌شود).
۲. لاگ را برای نامِ همان لبه بگردید تا کلیدهای دست‌خورده معلوم شوند.
۳. `docker compose stop edged`؛ برای هر کلید نسخهٔ پیش از حمله را از `history/` روی
   `store/<کلید>` برگردانید (مالک ۶۵۵۳۲، دسترسی ۰۶۰۰).
۴. چون کلیدهای خصوصی خوانده شده‌اند: `store/certificates` و `store/acme` را پاک کنید تا
   گواهی‌ها و حسابِ ACME تازه گرفته شوند (سقفِ Let's Encrypt را در نظر بگیرید) و گواهی‌های
   قبلی را revoke کنید.
۵. `docker compose start edged`.

## متغیرهای محیطی

| متغیر | پیش‌فرض | توضیح |
|---|---|---|
| `TLS_MODE` | `direct` | `direct` یا `tunnel` (بخشِ بالا) |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `NATS_NKEY_SEED` / `NATS_NKEY_SEED_FILE`, `NATS_INBOX_PREFIX` | — | هویتِ NATS (نقشِ `edge`) |
| `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` | — (راز) | خالی ⇒ بالا می‌آید، خطا در لاگ و **همه‌چیز رد می‌شود** |
| `SERVICE_ID` | `edge` | |
| `CERT_DIR` | — (الزامی) | ذخیره‌گاهِ پایدارِ گواهی‌ها؛ در `tunnel` کلیدِ تونل (`tunnel.key`) هم این‌جاست |
| `ACME_MODE` | `production` | `production` / `staging` / `local` |
| `ACME_EMAIL` | — | برای production و staging الزامی |
| `ACME_CA` | — | آدرسِ directoryِ دیگر (مثلاً Pebble) |
| `BOTS_DOMAIN` | — | فقط `direct`: wildcard و زیردامنه‌های پیش‌فرض (در `tunnel` از creator می‌آید) |
| `CLOUDFLARE_API_TOKEN` | — (راز) | با `BOTS_DOMAIN` در production/staging الزامی |
| `HTTP_ADDR` / `HTTPS_ADDR` | `:80` / `:443` | فقط `direct`؛ در container بهتر است پورتِ بالا + publish |
| `HEALTH_ADDR` | `:8092` | `/healthz` و `/readyz`؛ فقط داخلی |
| `MAX_BODY_BYTES` | `10485760` | سقفِ بدنهٔ درخواست |
| `LOG_LEVEL` | `info` | هر درخواست یک خط در `debug` (host، instance، status، مدت؛ بدونِ کوکی/query/بدنه) |
| `INSTANCE_ID` | hostname | |

`/readyz` یعنی NATS وصل است و `CERT_DIR` قابل‌نوشتن است؛ در `tunnel` یک وابستگیِ غیرِ
بحرانی (`edges`: چند لبه از چند لبه شنیده می‌شود) هم دارد.

### `edgenode` (سرورِ لبه)

| متغیر | پیش‌فرض | توضیح |
|---|---|---|
| `MAIN_PUBLIC_KEY` | — (الزامی) | کلیدِ عمومیِ تونلِ سرورِ اصلی |
| `STATE_DIR` | `/state` | کلیدِ خصوصیِ همین لبه؛ قابل‌نوشتن برای ۶۵۵۳۲ |
| `TUNNEL_PORT` | `51820` | UDP؛ دستورِ نصب آن را `443` می‌گذارد، چون فایروالِ خروجیِ سرورِ اصلی ۵۱۸۲۰ را می‌اندازد |
| `HTTPS_ADDR` / `HTTP_ADDR` / `HEALTH_ADDR` | `:8443` / `:8080` / `:8092` | سلامت هرگز publish نشود |
| `ACME_MODE`، `ACME_EMAIL`، `ACME_CA` | `production` | مثلِ edged |
| `LOG_LEVEL` | `info` | |

## درخواستِ خروجیِ ربات‌ها از لبه

ربات‌های محصولاتِ `OUTGOING_PRODUCTS` (پیش‌فرض `vpn`) روی شبکهٔ `cb-restricted` اجرا می‌شوند که
هیچ راهی به بیرون ندارد. پنلِ مشتری را از راهِ `cb-edged:8094` (و از آن‌جا سرورِ لبه) و تلگرام را
از راهِ `cb-tgproxy:8095` صدا می‌زنند. وقتی هیچ لبه‌ای جواب ندهد درخواست **شکست می‌خورد** و هرگز
از سرورِ اصلی فرستاده نمی‌شود؛ سفارشِ پرداخت‌شده منتظر می‌ماند (نه برگشتِ پول، نه اکانتِ دوم).
تا کلیدِ «درخواست از سرور لبه» در صفحهٔ «سرورهای لبه» خاموش است چیزی عوض نمی‌شود.

راه‌اندازی، به همین ترتیب:

1. موتورِ Docker سرورِ اصلی ۲۸ یا تازه‌تر باشد (`docker version`).
2. `agentd` تازه پیش از همه: نسخهٔ قدیمی درخواستِ شبکهٔ محدود را نادیده می‌گیرد.
3. در `.env`: `OUTGOING_KEY` (۳۲ نویسه یا بیشتر، مثلاً `openssl rand -hex 32`) و
   `OUTGOING_MIN_VERSION` (اولین نسخهٔ vpn که پروکسی را می‌شناسد). ربات‌های قدیمی‌تر مستقیم می‌مانند.
4. `compose.restricted.yml` را کنارِ بقیه بگذارید و به `COMPOSE_FILE` بیفزایید. سرویس‌هایی که به شبکه
   می‌پیوندند (postgres، nats و redis هم) دوباره ساخته می‌شوند: چند ثانیه قطعی.
   اگر `10.213.0.0/20` با شبکه‌ای تداخل دارد، `RESTRICTED_SUBNET` را عوض کنید.
5. دست‌کم یک لبه وصل و سالم باشد و «ارسال درخواست‌های ربات از این سرور»ش روشن؛ سپس کلیدِ اصلی را
   بزنید. ربات‌ها یکی‌یکی منتقل می‌شوند و صفحه شمارشان را نشان می‌دهد.

**پنلی که روی خودِ سرورِ اصلی است:** لبه‌ها هرگز به سرورِ اصلی وصل نمی‌شوند. پیش از زدنِ کلید، هر پنلِ
این‌چنینی را در `.env` بنویسید: `OUTGOING_HERE=<instance>@<host>:<port>` (چندتا با ویرگول) و `edged` را
دوباره بسازید. آدرسِ ساب پورتِ جدا دارد (مثلاً در 3x-ui)؛ آن را هم جدا بنویسید. فقط همان ربات و همان آدرس مستقیم می‌رود؛ وگرنه ربات پنلش را از دست می‌دهد.

برگشت: کلید را خاموش کنید و صبر کنید «از سرور لبه» صفر شود؛ بعد می‌شود overlay را برداشت.

`paneld`، `agentd` و `edged` فقط برای صدا زدنِ ربات‌ها روی این شبکه‌اند و اتصالی را که از آن برسد
می‌بندند (`RESTRICTED_SUBNET`، در خودِ برنامه، نه با قاعدهٔ شبکه). جداییِ شبکه روی Docker واقعی:

```sh
cd edge && go test -tags netproof ./netproof/ -v
```

## حالتِ local (فقط توسعه و تست)

`ACME_MODE=local`: یک CAِ محلی (ECDSA) یک بار ساخته و در `CERT_DIR/local-ca/` ذخیره
می‌شود (کلید با دسترسیِ `0600`) و برای هر نامی که CertMagic بخواهد گواهی می‌دهد، wildcard هم.
**هرگز در production نباید استفاده شود**؛ edged در لاگ با سطحِ error این را اعلام می‌کند.
بدونِ اینترنت و بدونِ Cloudflare کار می‌کند؛ کلِ مسیرِ تصمیم، گواهی و پراکسی را می‌شود
با `ca.crt` تأیید کرد.

## اجرا

```sh
docker build -f edge/Dockerfile -t registry/edged:<version> .   # از ریشهٔ مخزن
docker run --read-only --cap-drop ALL -v edge-certs:/certs -e CERT_DIR=/certs \
  -e HTTP_ADDR=:8080 -e HTTPS_ADDR=:8443 -p 80:8080 -p 443:8443 \
  -e NATS_URL=... -e SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)=... -e ACME_EMAIL=... \
  -e BOTS_DOMAIN=... -e CLOUDFLARE_API_TOKEN=... registry/edged:<version>
```

volumeِ `/certs` باید برای کاربرِ nonroot (۶۵۵۳۲) قابل‌نوشتن باشد.

## آزمایش

```sh
cd edge && gofmt -l . && go vet ./... && go test -race -count=1 ./...
```

**پیش از هر انتشار**، آزمایشِ سرتاسری (`./edge/e2e.sh`، از ریشه): برنامه‌های واقعیِ creatord،
edged، edgenode و vpnd را در containerهای `zz-edge-*` روی دو شبکه اجرا می‌کند؛ لبه از همان
مسیرِ صفحهٔ «سرورهای لبه» اضافه می‌شود و صفحهٔ اشتراک از داخلِ آن باز می‌شود. docker، curl و
`nats-server` روی `PATH` لازم است.

آزمایشِ درخواستِ خروجی (`./edge/e2e-out.sh`، حدود ۱۵ دقیقه): creatord، agentd، edged، tgproxy، دو
edgenode و رباتِ واقعیِ vpn با overlayهای `deploy/`؛ شبکهٔ محدود، خاموش‌شدنِ لبه (سفارش منتظر
می‌ماند و چیزی از سرورِ اصلی بیرون نمی‌رود)، رفتن به لبهٔ دوم، خاموش‌کردنِ کلید و برداشتنِ overlay.
شبکه‌های `cb-products` و `cb-restricted` نباید از پیش روی ماشین باشند؛ agentِ آزمایشی فقط
containerهای خودش را می‌بیند (`e2e/dockerfilter`).

monitord هم این‌ها را خبر می‌دهد: لبهٔ بی‌پاسخ، عوض‌شدنِ کلیدِ تونل، گواهیِ رو به پایان، رکوردِ DNS
نادرست («این رکوردها را حذف کنید») و رباتِ بدونِ سرورِ خروجی.

تست‌ها یک `nats-server` واقعی (باید روی `PATH` باشد، وگرنه skip می‌شوند) و یک creatorِ جعلی
دارند: تصمیمِ گواهی با handshakeِ واقعی (SNI) و تأییدِ زنجیره با CAِ محلی، «نه»/«خطا» ⇒
بدونِ گواهی، cache، مسیریابی و هدرها، ۴۰۴/۵۰۲، سقفِ بدنه، WebSocket، پورتِ ۸۰، wildcard در حالتِ
local و راز خالی.

## وضعیت

- کار می‌کند و تست‌شده: همهٔ بالا در حالتِ `local`.
- **تست‌نشده (نیازِ اینترنت):** DNS-01 روی Cloudflare و صدورِ واقعی از Let's Encrypt/staging.
  قبل از production یک بار با `ACME_MODE=staging` و zoneِ واقعی امتحان شود.

## چه چیزی این‌جا نیست

- راهِ دانلودِ image برای سرورِ لبهٔ تازه (فعلاً دستی).
- صفحهٔ «دامنه»، جدولِ دامنه‌ها و بررسیِ DNS (کارِ creator و panel).
- WAF.
