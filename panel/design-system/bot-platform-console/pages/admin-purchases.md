# Operator «خریدهای کاربران» (`#/admin/purchases`) — overrides

> `Admin.tsx` `AdminPurchasesPage` using the shared `PurchaseList` with `showUser`. Screenshots: `admin-purchases-{phone,desktop}-fa-{light,dark}.png`. See also `purchases.md` (same component).

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | Same issues as the customer list (kind «جدید» unclear, unit order «TON ۱», date+time, raw failure strings) plus: the user column shows `user:900000002` in a bordered Mono chip; no link to the user's other purchases or to the bot. | `admin-purchases-desktop-fa-dark.png` | `content-priority`, `number-tabular` |
| 2 | No filter (state/user/date), no search, no totals — an operator looking for failed purchases scans 100 rows; the cap of 100 is silent. | `Admin.tsx` | `data table mobile` |
| 3 | Failed/refused purchases are visually the same weight as completed ones; no way to see the reason except a muted line. | `PurchaseList` | `color-not-only`, `error-recovery` |
| 4 | Phone variant hides the user id in the meta line (code chip), hard to scan. | code | `consistency` |

## 2. Redesign
1. **PageHeader**: h1 «خریدهای کاربران», lead «خرید و تمدید همهٔ کاربران.»; right side: totals chip «امروز ۲ خرید · ۷ روز ۸ خرید» (data already in stats).
2. **Toolbar**: search (user id / bot), state chips «همه · موفق · ناموفق · در حال انجام», date range preset select (امروز / ۷ روز / ۳۰ روز).
3. **Table/rows** via the shared `ResponsiveList`: date · کاربر (Mono id with copy; click filters to this user) · ربات · شرح (خرید جدید / تمدید · طرح) · مبلغ · وضعیت chip. Failed rows tinted with the danger-soft token and carry the **human reason** + raw code in a disclosure (operator wants the code: «جزئیات فنی»).
4. Paging 50/page; footer totals for the filtered set: «جمع موفق: …».
5. Empty/loading/error as in `purchases.md`; empty-filter has «پاک‌کردن فیلترها».

### 2.2 Phone vs desktop
Phone: card rows with chip + amount; user id on line 3 with copy; filters collapse to a «فیلتر» button opening a dialog. Desktop: table with filters inline.

## 3. Acceptance
390/1440 fa/en light/dark: 0 rows, mixed states, filtered, 3 pages. Failed purchases findable within one glance; user id copyable; same row component and tokens as the customer purchases page.
