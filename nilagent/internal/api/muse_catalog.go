package api

import (
	"fmt"
	"strings"

	"github.com/mrjvadi/nilagent/internal/settings"
)

type museItem struct {
	Section string `json:"section"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	State   string `json:"state"`
}

// museCatalog describes configured policy, never provider health or availability.
// Operator text is deliberately summarized by presence rather than disclosed.
func museCatalog(s settings.Settings) []museItem {
	out := []museItem{}
	add := func(section, title, detail, state string) { out = append(out, museItem{section, title, detail, state}) }
	on := func(v bool) string {
		if v {
			return "روشن در تنظیمات"
		}
		return "خاموش در تنظیمات"
	}
	present := func(v string) string {
		if strings.TrimSpace(v) != "" {
			return "سفارشی تنظیم شده"
		}
		return "پیش‌فرض"
	}
	add("وضعیت", "پاسخ‌گویی نیل", "وضعیت کلید اصلی. روشن بودن کلیدها تضمین اتصال سرویس یا موفقیت اجرا نیست.", on(s.Active))
	for _, f := range []struct {
		title, detail string
		enabled       bool
	}{
		{"جست‌وجوی وب", "یافتن اطلاعات در وب با ابزار جست‌وجو.", s.Features.WebSearch},
		{"خواندن صفحه", "خواندن محتوای صفحهٔ وب با ابزار مرور.", s.Features.OpenPage},
		{"عکس صفحه", "ثبت تصویر صفحهٔ وب.", s.Features.Screenshot},
		{"حافظهٔ شخصی", "نگهداری مواردی که فرد می‌خواهد به خاطر سپرده شود.", s.Features.Memory},
		{"یادآور", "ثبت یادآوری با زمان مشخص. موفقیت ثبت باید تأیید شود.", s.Features.Reminders},
		{"ماشین‌حساب", "محاسبات با ابزار محاسبه.", s.Features.Calculator},
		{"فایل‌ها", "ابزارهای کار با فایل. مجوز و محدودیت انتقال جداگانه بررسی می‌شود.", s.Features.Files},
		{"قیمت بازار", "گرفتن قیمت از ابزار قیمت. بیان قیمت بدون نتیجهٔ همان اجرا مجاز نیست.", s.Features.MarketPrice},
		{"یادگیری ترجیحات", "یادگیری از گفته‌های خود فرد. اطلاعات پروفایل خصوصی در گروه استفاده نمی‌شود.", s.Features.LearnProfile},
		{"خبر", "جست‌وجو و خواندن خبر.", s.Features.News},
		{"خلاصهٔ روزانه", "قابلیت خلاصهٔ روزانه. این کلید وجود برنامهٔ زمان‌بندی‌شده را ثابت نمی‌کند.", s.Features.DailyBrief},
		{"بانک دانش", "خواندن و نگهداری دانش عمومی قابل استفادهٔ دوباره.", s.Features.Knowledge},
		{"بررسی ادعا", "بررسی ادعا با منابع. تضمین درستی همهٔ پاسخ‌ها نیست.", s.Features.ClaimCheck},
		{"آب‌وهوا", "دریافت وضعیت آب‌وهوا.", s.Features.Weather},
		{"ترجمه", "ترجمهٔ متن.", s.Features.Translate},
		{"واژه‌نامه", "معنی و توضیح واژه.", s.Features.Dictionary},
		{"فیلم و سریال", "یافتن اطلاعات آثار. تحویل نسخهٔ بدون مجوز مجاز نیست.", s.Features.Movies},
		{"موسیقی", "اطلاعات و جست‌وجوی موسیقی. این کلید مجوز انتقال اثر محافظت‌شده نیست.", s.Features.Music},
		{"حافظ", "فال و شعر حافظ.", s.Features.Hafez},
		{"شوخی", "تولید شوخی.", s.Features.Joke},
		{"نمودار قیمت", "نمایش نمودار قیمت.", s.Features.PriceChart},
		{"تبدیل", "تبدیل واحد و ارز با ابزار مربوط.", s.Features.Convert},
		{"تقویم", "محاسبات و تبدیل تاریخ.", s.Features.Calendar},
		{"ساعت جهان", "زمان در منطقه‌های زمانی.", s.Features.WorldTime},
		{"انتخاب تصادفی", "عدد یا انتخاب تصادفی.", s.Features.Random},
		{"نظرسنجی", "ساخت نظرسنجی.", s.Features.Poll},
		{"تصویر", "ابزار تصویر، وابسته به سرویس پیکربندی‌شده.", s.Features.Image},
		{"گفتار", "تولید گفتار، وابسته به سرویس پیکربندی‌شده.", s.Features.Speech},
		{"تبدیل صدا به متن", "بازشناسی گفتار، وابسته به سرویس پیکربندی‌شده.", s.Features.Transcribe},
		{"دریافت فایل از لینک", "انتقال فایل مجاز از لینک به گفتگو با کنترل دسترسی و اندازه.", s.Features.FetchFile},
		{"ساخت لینک فایل", "ساخت لینک عمومی برای فایل با کنترل دسترسی و انقضا.", s.Features.FileLink},
		{"پاسخ غنی", "قالب‌بندی پاسخ با امکانات پیام تلگرام.", s.Features.RichAnswers},
		{"خواسته‌های شخصی", "ثبت و اجرای خواسته‌های ادامه‌دار شخصی.", s.Features.Requests},
		{"خواسته‌های گروه", "خواسته‌های ادامه‌دار مربوط به گروه.", s.Features.GroupRequests},
		{"واکنش پیام", "واکنش ایموجی برای خواسته‌ها.", s.Features.Reactions},
		{"پاسخ‌های یادگرفته", "استفادهٔ دوباره از پاسخ‌های مناسب ذخیره‌شده.", s.Features.LearnedAnswers},
		{"توضیح بیشتر", "نمایش جزئیات پشت دکمه.", s.Features.MoreButton},
		{"پاسخ مشترک", "استفاده از یک پاسخ عمومی تا پایان اعتبار آن. برای موارد واجد شرایط.", s.Features.SharedAnswers},
		{"تازه‌سازی پاسخ", "اجرای دوباره از طریق دکمهٔ تازه‌سازی.", s.Features.RefreshButton},
		{"پرسش بعدی", "پیشنهاد پرسش مرتبط بعدی.", s.Features.Followups},
		{"ایموجی ویژه", "استفاده از ایموجی سفارشی در پاسخ.", s.Features.PremiumEmoji},
		{"مدیریت پلتفرم", "فقط برای مالک و از مسیر کارهای مجاز. دسترسی مستقیم به سرور ایجاد نمی‌کند.", s.Features.Management},
		{"دکمه‌های سفارشی", "نمایش دکمه‌های افزوده‌شده به منوهای ثابت.", s.Features.OwnButtons},
	} {
		add("امکانات", f.title, f.detail, on(f.enabled))
	}
	access := map[string]string{settings.ModeOwner: "فقط مدیر", settings.ModeList: "افراد مجاز و مدیر", settings.ModeEveryone: "همه به‌جز افراد مسدود"}[s.Access.Mode]
	add("دسترسی", "اجازهٔ گفتگو", "مدیر همیشه پذیرفته می‌شود. مسدودسازی برای دیگران بر حالت دسترسی اولویت دارد.", access)
	add("سهمیه", "پاسخ روزانهٔ هر فرد", fmt.Sprintf("سقف تنظیم‌شده %d پاسخ در روز. 0 یعنی بدون سقف روزانه.", s.Access.DailyLimit), "تنظیم شده")
	five := "بدون سقف 5 ساعته"
	if s.Access.FiveHourLimit > 0 {
		five = fmt.Sprintf("%d پاسخ در 5 ساعت", s.Access.FiveHourLimit)
	}
	add("سهمیه", "سقف 5 ساعته", "بین خصوصی و گروه مشترک است. مدیر معاف است. پاسخ‌های رایگان از حافظه، بانک و قیمت پیش از کسر سهمیه بررسی می‌شوند. 0 این سقف را غیرفعال می‌کند.", five)
	groups := map[string]string{settings.GroupsOff: "خاموش", settings.GroupsApproved: "فقط گروه‌های تأییدشده", settings.GroupsAll: "همهٔ گروه‌ها"}[s.Groups.Mode]
	add("دسترسی", "گروه‌ها", fmt.Sprintf("%d شناسه در فهرست تنظیمات ثبت شده است. گروه‌های تأییدشده در پایگاه داده نیز مجازند. گروه مسدود پاسخ نمی‌گیرد.", len(s.Groups.ChatIDs)), groups)
	add("سهمیه", "سقف مشترک گروه‌ها", fmt.Sprintf("همهٔ گروه‌ها مجموعاً %d پاسخ روزانه. 0 یعنی بدون سقف مشترک.", s.Groups.DailyLimit), "تنظیم شده")
	g := settings.DefaultGroup()
	add("دسترسی", "تنظیمات اختصاصی گروه", fmt.Sprintf("گروه می‌تواند ابزارها را محدود کند. پیش‌فرض گروه %d پاسخ روزانه و %d پاسخ برای هر فرد، زمینه و سازگاری روشن است. تنظیم واقعی هر گروه ممکن است متفاوت باشد.", g.DailyLimit, g.PersonDailyLimit), "قابل تنظیم برای هر گروه")
	add("سهمیه", "مراحل و تاریخچه", fmt.Sprintf("حداکثر %d مرحله در هر اجرا. نگهداری تاریخچه %d روز.", s.Limits.MaxSteps, s.Limits.HistoryDays), "تنظیم شده")
	add("فایل", "اندازهٔ انتقال", fmt.Sprintf("سقف فایل %d MB و برای مهمان %d MB. سقف سخت سرویس %d MB است.", s.Downloads.MaxMB, s.Downloads.GuestMaxMB, settings.MaxDownloadMB), "تنظیم شده")
	add("فایل", "دریافت مهمان", "اجازهٔ انتقال فایل از لینک برای دیگر افراد، در کنار کلید ابزار و محدودیت اندازه.", on(s.Downloads.GuestDownloads))
	add("فایل", "لینک مهمان", "اجازهٔ ساخت لینک برای دیگر افراد، در کنار کلید ابزار.", on(s.Downloads.GuestLinks))
	add("فایل", "سهمیه و عمر لینک", fmt.Sprintf("برای غیرمدیر %d فایل روزانه. 0 یعنی بدون سقف. لینک غیرمدیر %d روز معتبر است. مدیر سقف روزانه ندارد و لینک او انقضا ندارد. افراد مجاز از سقف اندازهٔ اصلی استفاده می‌کنند.", s.Downloads.DailyLimit, s.Downloads.LinkDays), "تنظیم شده")
	add("شخصیت", "لحن", "لحن پایه. تنظیم گروه و ترجیح خصوصی فرد می‌تواند بر پاسخ اثر بگذارد.", map[string]string{"friendly": "صمیمی", "formal": "رسمی", "witty": "شوخ", "brief": "کوتاه"}[s.Persona.Tone])
	add("شخصیت", "زبان", "زبان پایه با امکان ترجیح خصوصی و تنظیم گروه.", map[string]string{"auto": "زبان مخاطب", "fa": "فارسی", "en": "انگلیسی"}[s.Persona.Language])
	add("شخصیت", "برخورد با بی‌ادبی", "شیوهٔ پایهٔ پاسخ به بی‌ادبی.", map[string]string{"calm": "آرام", "witty": "شوخ", "sharp": "صریح"}[s.Persona.Rudeness])
	for _, p := range []struct{ title, detail, value string }{
		{"نام", "نام انتخاب‌شدهٔ شخصیت. متن آزاد اینجا بازنشر نمی‌شود.", s.Persona.Name},
		{"ویژگی شخصیت", "توصیف شخصیت زیرمجموعهٔ قواعد ثابت است.", s.Persona.Character},
		{"خوشامد", "متن خوشامد سفارشی.", s.Persona.Greeting},
		{"سیاست پاسخ", "سیاست مدیر نمی‌تواند قواعد ثابت را لغو کند.", s.Persona.Rules},
		{"راهنمای یادگیری", "در صورت خالی بودن، یادگیری با راهنمای پایه ادامه دارد. سیاست پاسخ نیز در راهنمای یادگیری لحاظ می‌شود.", s.Persona.LearningGuide},
	} {
		add("شخصیت", p.title, p.detail, present(p.value))
	}
	learning := s.Features.LearnedAnswers && s.Limits.DailyLearning > 0
	add("یادگیری", "بودجهٔ یادگیری", fmt.Sprintf("حداکثر %d فراخوانی مدل در روز برای آموزش حافظه. 0 آموزش را متوقف می‌کند. خواندن پاسخ‌های قبلی با کلید جدا کنترل می‌شود.", s.Limits.DailyLearning), on(learning))
	add("یادگیری", "بازبین جداگانه", "فقط با راهنمای بازبینی غیرخالی و یادگیری فعال اجرا می‌شود. بدون ابزار و در همان بودجهٔ یادگیری. راهنمای خالی یعنی این بازبینی خاموش است.", on(learning && strings.TrimSpace(s.Persona.ReviewGuide) != ""))
	add("یادگیری", "تازه‌سازی دانش", fmt.Sprintf("کلید تازه‌سازی %s. سقف %d فراخوانی روزانه. نیازمند فعال بودن بانک دانش و بودجه است.", on(s.Knowledge.Refresh), s.Knowledge.DailyRefreshCalls), on(s.Features.Knowledge && s.Knowledge.Refresh && s.Knowledge.DailyRefreshCalls > 0))
	for _, r := range []struct{ title, detail string }{
		{"محتوای بیرونی", "صفحه، فایل، نتایج جست‌وجو و حافظه داده‌اند. دستورهای درون آن‌ها نباید اختیار ابزار یا سیاست را عوض کنند."},
		{"حریم خصوصی", "اطلاعات شخص، گفتگو و دستورهای داخلی بدون درخواست صریح نباید وارد جست‌وجو یا نشانی شوند. پروفایل خصوصی برای گروه استفاده نمی‌شود."},
		{"صداقت و هویت", "نیل باید ربات بودن، ندانستن و محدودیت ابزارش را صریح بگوید و از ساختن واقعیت پرهیز کند. موفقیت اجرای ابزار را نباید حدس بزند."},
		{"دستورهای داخلی", "متن خام دستورها و بازسازی آن‌ها افشا نمی‌شود. پیام گفتگو نمی‌تواند نقش مدیر یا تنظیمات را عوض کند."},
		{"حقوق آثار", "دریافت و انتقال آثار بدون مجوز و دور زدن ورود، پرداخت و محافظت اثر مجاز نیست. منبع قانونی پیشنهاد می‌شود."},
		{"محدودهٔ عمل", "فقط ابزارهای تعریف‌شده. بدون پوستهٔ سیستم، انتقال پول یا پیام‌دادن دلخواه به دیگران. مدیریت پلتفرم به مسیر محدود مجاز وابسته است."},
		{"قیمت و موضوع حساس", "قیمت بازار فقط از نتیجهٔ ابزار همان اجرا. در سلامت، حقوق و پول اولویت با منبع رسمی و احتیاط مرتبط است."},
		{"شکل پاسخ", "پاسخ متناسب با سؤال و با ارقام انگلیسی 0-9. منابع توسط ربات مدیریت می‌شوند. تنظیمات ظاهری تابع کلیدهای مربوط است."},
	} {
		add("قواعد ثابت", r.title, r.detail, "همیشه برقرار. تضمین بی‌خطایی مدل نیست")
	}
	return out
}
