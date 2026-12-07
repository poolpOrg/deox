# Business days: a design sketch

Status: done. Every step of "How it would be built" has shipped, and
its *Done* paragraph says what was built and how it is tested. It was
written to find out what a program that settles trades, accrues interest or counts days to a deadline
needs from std/time, what belongs in std and what does not, and how
holiday calendars can be data a program loads rather than tables the
toolchain carries. The open questions at the end are still open.

Issue: [#74](https://github.com/poolpOrg/deox/issues/74).

## Why

std/time has instants (`time.Date`, a moment shown at an offset), zones
read from the IANA database, and durations in nanoseconds. It has no
calendar day: a `Date` at midnight UTC stands for one, and adding
`24 * time.hour` to it is a day later only until a zone with summer
time is involved. Above that day there is nothing. A payments service
that settles "T+2" counts two business days after the trade, skipping
weekends and the target market's holidays. A loan accrues interest for
a year fraction that a convention fixes, ACT/360 or 30/360, and a
payment date that falls on a holiday moves by a roll convention,
modified following being the usual one. Each program writes these
again today, and each gets the edge cases wrong in its own way: the
31st under 30/360, the end of the month under modified following, a
date past the last year the holiday table covers.

The ways other languages offer this:

- **Nothing in the standard library.** Go, Rust, Java and Python have
  civil dates (Go only in `cloud.google.com/go/civil`; Java's
  `LocalDate`, Python's `datetime.date`, Rust's chrono `NaiveDate`) and
  no business days. The finance libraries do it: QuantLib (C++, with
  Python bindings) and OpenGamma Strata (Java) have calendars, rolls,
  day counts and schedules.
- **Holidays as code.** QuantLib writes each market's calendar as a C++
  function of the year: Easter, "the first Monday of May", a closure
  decreed for one year. Python's `holidays` package does the same for
  countries. A new closure needs a new release.
- **Holidays as data.** Strata's `HolidayCalendar` is built from a list
  of dates with a weekend and a range it covers, and asking about a
  date outside the range is an error rather than a guess. Banks buy the
  lists (Copp Clark, Bloomberg's CDR); exchanges publish theirs a year
  or two ahead. NumPy's `busday_offset` and `busday_count` take a week
  mask and an array of holidays, and nothing else.
- **Day counts** are ISDA's 2006 definitions (§4.16) in every library
  that has them, returned as a `double`. Strata and QuantLib both
  compute ACT/360 as `days / 360.0`.

## Decision: what goes where

- **`time.Day`, a civil date, goes in std/time.** It is not finance:
  a birthday, a due date, a log's day are days, not instants, and every
  program above needs one.
- **Calendars, rolls and business-day arithmetic go in std, as
  `time/business`**, with no holiday data in it. The mechanism is small,
  fixed, and the same for a bank, a logistics service counting delivery
  days and a payroll: a weekend, a sorted list of holidays, the range
  the list covers. This is NumPy's division, and Strata's.
- **Day counts go in std, as `time/daycount`.** They are a closed set,
  unchanged since ISDA 2006, a few lines each, and std already holds
  `math/decimal` "for money" (SPEC §8.2): a `Decimal` without a year
  fraction is half of the interest computation.
- **Holiday data does not go in std.** The zones are the system's
  (zone_load.dx reads `/usr/share/zoneinfo`), and no system has a
  database of business holidays. Data in std would change with
  governments and exchanges, not with the toolchain, and a program
  built with an older toolchain would settle on a day a newer one knows
  to be closed. A program loads its calendars: a file read at start, or
  a file it embeds (`@embed`, SPEC §8.5), which `deox get` fetches and
  hashes with the module that carries it. Who publishes such a module
  is an open question below; nothing in std waits for it.
- **Schedules** (the coupon dates of a bond or a swap, stubs, IMM
  dates, end-of-month rules) stay out of this sketch. They are built
  from the pieces above and are a library of their own.

## The design

### A day

```
let d = time.day(2026, 11, 27) or panic("no such day")
println(f"{d}")                         // 2026-11-27
println(f"{d.weekday()}")               // 5, a Friday, Sunday being 0
let e = d.add_days(3)                 // 2026-11-30
let m = time.day(2026, 1, 31)?.add_months(1)   // 2026-02-28
assert(e.days_since(d) == 3 && d < e, "")
let noon = d.at(12, 0, 0, 3600)       // a time.Date, 12:00+01:00
let today = time.now_utc().to_day()   // the day of an instant, at its offset
```

`Day` is a struct with one private field, the number of days since
1970-01-01, so it is a plain value that copies like an integer, is
equal, ordered (`compare`) and hashed by that number, and is a map key.
`time.day(year, month, day)` checks its arguments and is `None` for the
31st of February, unlike `time.date`, which stores its fields as given
(a choice std/time made for instants and cannot take back).

- **Fields** are methods: `year()`, `month()` (1 to 12), `day()`,
  `weekday()` (0 for Sunday, as `Date.weekday()`), `yearday()`,
  `is_month_end()`.
- **Arithmetic** is `add_days(n)`, `days_since(other)`, and
  `add_months(n)` and `add_years(n)`, which keep the day of the month
  and clamp it to the month's last: January 31st plus a month is
  February 28th or 29th, February 29th plus a year is February 28th.
  This is Java's, Strata's and chrono's, and what a tenor of "1M"
  means before a roll moves it. There is no `d + 1`: an operator's
  method takes two operands of one type (SPEC §11.9), and a day plus a
  day is nothing.
- **Text** is ISO 8601's `2026-11-27`: `format()`, and
  `time.parse_day(s)`, an `Option[Day]`, which takes exactly that form.
- **Between a day and an instant**: `d.at(hour, minute, second, offset)`
  is a `Date`, and `date.to_day()` the day its fields show, at its own
  offset. A zone's midnight is `time.zoned(d.at(0, 0, 0, 0), zone)`,
  which resolves a wall time that summer time skips.

### A calendar

```
@embed("calendars/target.txt")
let target_text: string

let target = business.parse(target_text)?
let t2 = target.add_business_days(trade, 2)?
let pay = target.adjust(coupon, business.Roll.ModifiedFollowing)?
```

A `business.Calendar` is a name, the days of the week that are not
business days, the holidays in order, and the first and last day the
holidays are known for. A day is a business day when it is not a
weekend day and not a holiday.

- **Made from data**: `business.parse(text)` reads

  ```
  # TARGET, the ECB's settlement calendar
  calendar TARGET
  weekend sat sun
  covers 2000-01-01 2030-12-31
  2026-01-01 New Year's Day
  2026-04-03 Good Friday
  ```

  one holiday a line, its name optional, `#` to the end of a line a
  comment, the days in any order and each once. A day outside `covers`
  is an error, a weekend day listed as a holiday is not (a closure on
  a Saturday is still a closure in a file someone else writes).
  `business.calendar(name, weekend, holidays, first, last)` makes the
  same from values, and `business.weekends(weekend)` a calendar with no
  holidays, which covers every day.
- **Joined**: `a.join(b)` is closed when either is, over the range both
  cover: the calendar of a payment in euros between a London and a
  Frankfurt account. Its name is `TARGET+GBLO`.
- **Out of range is an error, not a guess.** Every question about a day
  outside `first..last` returns `Err(OutOfRange(...))`, so a schedule
  running past the data says so instead of treating Christmas 2031 as
  a business day. That makes `is_business(d)` a
  `Result[bool, CalendarError]`; a program that wants a bool over a
  range it has checked writes `cal.covers(d)` first, or `?`.

### Rolls and arithmetic

`business.Roll` is `Unadjusted`, `Following`, `ModifiedFollowing`,
`Preceding` and `ModifiedPreceding` (ISDA 2006 §4.12, with
`ModifiedPreceding` as Strata has it). `cal.adjust(d, roll)` moves a
day that is not a business day: forward, back, or forward unless that
leaves the month and then back (and the mirror).

`cal.add_business_days(d, n)` is the `n`th business day after `d`, `d`
itself not counted whether or not it is one, and before `d` for a
negative `n`; `n == 0` is `adjust(d, Following)`. This is QuantLib's
`advance` and what "T+2" means: a trade on a Saturday settles on the
Tuesday. NumPy's `busday_offset` rolls the start first and then counts,
which settles that trade on the Wednesday; the doc comment says so,
since a reader porting code from Python will meet it.

`cal.business_days_between(a, b)` counts the business days in `a..b`,
`a` counted and `b` not (NumPy's `busday_count`); negative when `b` is
before `a`. Excel's `NETWORKDAYS` counts both ends, and the doc comment
says that too. Neither walks the days: whole weeks are counted at
once and the holidays found with `binary_search`, so thirty years cost
the same as a week.

### Day counts

```
let yf = daycount.Act360.fraction(start, end)        // a daycount.Fraction
let interest = yf.of(notional.mul(rate)?, 2, decimal.Rounding.HalfEven)?
```

`daycount.Convention` is `Act360`, `Act365Fixed`, `ActActISDA`,
`Thirty360` (the bond basis of ISDA 2006 §4.16(f)), `ThirtyE360`
(§4.16(g), Eurobond) and `ThirtyE360ISDA` (§4.16(h)), with
`c.fraction(start, end)`. The last needs to know whether `end` is the
termination date, for its February rule, and takes it:
`ThirtyE360ISDA.fraction_to(start, end, maturity)`; calling
`fraction` on it is an error value saying so. `ActActICMA` needs the
coupon period and its frequency, `daycount.act_act_icma(start, end,
period_start, period_end, per_year)`.

A year fraction is not a float. `Fraction` is a numerator and a
denominator, both `int`: ACT/360 over 91 days is 91/360, ACT/ACT ISDA
across a year end is `(a * 365 + b * 366) / (365 * 366)`. `to_f64()`
gives the float, and `of(amount, scale, rounding)` multiplies a
`Decimal` by it and rounds once, at the end, as `Decimal.div` does,
so interest on a notional is exact up to the one rounding the program
names. Strata and QuantLib round twice, the fraction to a double and
the product after.

## Errors

Library errors are values with messages that say what to do:

```
business: 2031-01-02 is past the data of calendar TARGET, which
          ends 2030-12-31; load a calendar that covers 2031
business: line 7: 2026-02-30 is not a day
business: line 9: 2026-05-01 is listed twice
business: line 3: weekend takes day names, mon to sun: got "saturday"
daycount: ThirtyE360ISDA needs the maturity for its February rule;
          call fraction_to(start, end, maturity)
```

No checker error is new: every piece is a library.

## Alternatives not taken

- **`Day` as `type Day = int`**, as `Duration` is: `d + 1` would read
  as tomorrow, and `a + b` and `a * 7` would compile and mean nothing.
  A struct's methods say what each operation is.
- **Holiday rules in std** (Easter, "the last Monday of May", the
  observed Monday of a Sunday holiday) with calendars written as
  functions, QuantLib's way: one release per decree. The rules are
  offered as helpers for a program that generates its data (step 5),
  not as the calendars.
- **Holidays in std as data**, as a tzdata: no system ships it, so std
  would be its only source and its release the only update.
- **`is_business` as a bool that panics out of range**: a panic is a
  bug (SPEC §7.6), and a schedule longer than the data is not one.
- **Year fractions as `float`**: the double rounding above, in the one
  place money code cannot have it.

## How it would be built

Each step stands alone, with its own test:

1. **`time.Day`** in std/time (a new day.dx): `time.day`,
   `time.parse_day`, the fields, `add_days`, `days_since`, `add_months`,
   `add_years`, `is_month_end`, `format`, `compare`, `at` and
   `Date.to_day`. Test: std/time's tests for each, the clamping at
   every month end of a leap and a common year, days before 1970 and
   before year 0, `parse_day` refusing every other form, and a day
   through `at` and `to_day` back at offsets either side of midnight.

   *Done.* `time.Day` is in std/time/day.dx, a struct whose one private
   field counts the days since 1970-01-01, with the API above and two
   more: `time.day_from_days(n)` and `d.days()`, the count both ways,
   for a program that stores days as integers. `format` writes a year
   of at least four digits with a minus sign before year 0, and
   `parse_day` reads back exactly that, so every day round-trips; a
   year of five digits or more has no leading zero. Tested by
   std/time/day_test.dx: the refused days, fields across year 0 and
   800,000 days either side of the epoch against `time.day`,
   weekdays against `Date.weekday()`, every month end of a leap and a
   common year, `add_months` from every month end by -14 to 14 months,
   the leap day under `add_years`, a list of refused texts, `at` and
   `to_day` at offsets either side of midnight, and days as set keys.
2. **Calendars** in std/time/business: `Calendar`, `calendar`,
   `weekends`, `parse`, `join`, `covers`, `is_business`, `holidays`, and
   `CalendarError` with the messages above. Test: each error of
   `parse`, a joined calendar's range and days, `OutOfRange` at both
   ends.

   *Done.* std/time/business/business.dx has `Calendar` with the API
   above and four more: `name()`, `weekend()`, `first()` and `last()`,
   and `is_holiday(d)`, a holiday whatever its weekday. `holidays`
   takes a range, `holidays(from, to)`, both included, and is
   `OutOfRange` past the data like every other question. Three things
   the sketch left open were settled this way. `parse` needs its
   `calendar`, `weekend` and `covers` lines, each once and before the
   holidays, and `weekend` alone is an empty weekend; the holidays'
   names are for the reader and are not kept. `join` is a `Result`,
   `Invalid` when the two calendars share no day, rather than a
   calendar that covers nothing. `weekends(weekend)` is named by its
   days, `sat sun`, and covers every day by a range far past any day
   arithmetic reaches. `CalendarError` is `OutOfRange(calendar, day,
   first, last)`, `Syntax(line, why)` and `Invalid(why)`, and every
   message says what to write instead. Tested by
   std/time/business/business_test.dx: a calendar read with comments,
   carriage returns and holidays out of order, each of seventeen
   errors of `parse` by its message, the four of `calendar`,
   `OutOfRange` at both ends of `is_business`, `is_holiday` and
   `holidays`, a joined calendar's range, weekend and holidays, a
   join with a calendar of weekends alone, and a join of calendars
   that share no day.
3. **Rolls and business-day arithmetic**: `Roll`, `adjust`,
   `add_business_days`, `business_days_between`. Test: each roll at a
   month end and over a holiday; `add_business_days` and
   `business_days_between` against a day-by-day walk over every start
   in four years and `n` from -30 to 30; and vectors drawn by a script
   from NumPy's `busday_offset` and `busday_count`
   (`scripts/busday_vectors.py`, checked in with its output, as
   `scripts/decimal_vectors.py` is), so the test needs no Python.

   *Done.* std/time/business/business.dx has `Roll`, `adjust`,
   `add_business_days` and `business_days_between` as above, with
   three things settled. Every question checks its day, so
   `adjust(d, Unadjusted)` is `OutOfRange` past the data too; the
   modified rolls look no further than the month, so a month that
   ends where the data does still rolls back inside it. A calendar
   whose weekend is every day of the week has no business day, and
   arithmetic on it is `Invalid` rather than a walk without end.
   `business_days_between(a, b)` with `b` before `a` is NumPy's: minus
   the business days after `b` up to `a`, `a` counted and `b` not, so
   it is not minus `business_days_between(b, a)`. A calendar keeps,
   beside its holidays, how many of them fall on a weekday, so a count
   is whole weeks, at most six days and two binary searches;
   `add_business_days` jumps by whole weeks with that count and walks
   the last few days. Tested by std/time/business/business_test.dx:
   each roll on a business day, over Easter, at both ends of a month
   and over Christmas; a month that ends with the data; `OutOfRange`
   and `Invalid` of each function; T+2 from a Saturday and over
   Easter; and `add_business_days` and `business_days_between` against
   a day-by-day walk from every day of 2025 to 2028 with `n` from -30
   to 30, under a weekend of Saturday and Sunday and one of five days.
   And by std/time/business/vectors_test.dx, 2,400 cases over TARGET
   and a calendar of drawn holidays with a Friday and Saturday
   weekend, answered by NumPy's `busday_offset` and `busday_count` and
   written by scripts/busday_vectors.py.
4. **Day counts** in std/time/daycount: `Convention`, `Fraction` with
   `to_f64` and `of`, and `act_act_icma`. Test: the worked examples of
   ISDA's 2006 definitions and of its "EMU and market conventions"
   note for every convention, the 31st and February ends of 30/360's
   three forms, ACT/ACT ISDA across one and several year ends, and
   `of` against `Decimal.div` at the same scale and rounding.

   *Done.* std/time/daycount/daycount.dx has `Convention` with `name`,
   `fraction` and `fraction_to`, `act_act_icma`, and `Fraction` with
   `to_f64`, `of`, `numerator`, `denominator`, `add`, `format` and
   `ratio(num, den)` to make one. Settled on the way: `fraction` is a
   `Result`, so that `ThirtyE360ISDA.fraction` is the error
   `NeedsMaturity` rather than a guess, and `fraction_to` is a plain
   `Fraction`, the maturity ignored by every other convention. A
   variant is named with its enum where nothing is wanted, so the
   call is `daycount.Convention.Act360.fraction(start, end)?`. A
   fraction is kept in lowest terms with its denominator positive,
   and from a later day to an earlier one it is minus the fraction the
   other way. ACT/ACT ISDA is `(366 a + 365 b) / (365 * 366)` with `a`
   the days in common years and `b` those in leap years.
   `act_act_icma` takes one
   coupon period and refuses days outside it; a long stub is the sum,
   by `add`, of a call for each notional period. Tested by
   std/time/daycount/daycount_test.dx: the five ACT/ACT examples of
   the EMU note under ISDA and four under ICMA to their eleven
   decimals, its long first period as two periods added; ACT/ACT ISDA
   across one and several year ends and backwards; nine pairs of days
   at the 30th, the 31st and the end of February under all three
   30/360 forms, and 30E/360 (ISDA) at and off the maturity; every
   error by its message; and `of` against `Decimal.div` over two
   hundred amounts in three roundings, with the result off by two
   dollars when the fraction is rounded first.
5. **Rules for building data**: `business.easter(year)` (the Gregorian
   computus), `nth_weekday(year, month, weekday, n)`,
   `last_weekday(year, month, weekday)` and `observed(d, rule)` for a
   holiday moved off a weekend, and an example under examples/ that
   writes TARGET's file for a range of years from its six rules. Test:
   `easter` against a published table of 1900 to 2100, and the example's
   output in `TestPrograms`.

   *Done.* std/time/business/business.dx has `easter(year)`,
   `nth_weekday`, `last_weekday`, and `observed(d, rule)` with
   `Observance`: `NextMonday`, `NearestWeekday` and `SundayToMonday`,
   the British, American and Japanese rules. `easter` panics before
   1583, the first year of the Gregorian calendar; `nth_weekday` and
   `last_weekday` are `None` for a month, a weekday or an `n` out of
   range, and for a fifth weekday the month does not have. `observed`
   moves one holiday; two that land on one day, a Christmas and a
   Boxing Day on a weekend, are the program's to part, and its doc
   comment shows how. examples/target.dx prints TARGET's file for a
   range of years from its six days and reads it back with `parse`
   before printing it. Tested by std/time/business/business_test.dx:
   `easter` against the US Census Bureau's table of Easter from 1600
   to 2099 (std/time/business/easter_test.dx, which has no 2100), the
   nth and last weekday of every month of four years against each
   other, and each observance on a Saturday, a Sunday and a Monday;
   and by the example's output for 2026 and 2027 in `TestPrograms`.

## Open questions

- **A module of holiday data.** Whether the project publishes one (a
  repository of calendar files a program requires and embeds), who
  keeps it current, and which calendars it starts with. Nothing in the
  steps waits for it.
- **Weekdays as an enum.** `Date.weekday()` is an `int` and `Day`
  follows it; `time.Weekday.Friday` would read better in a weekend and
  in `nth_weekday`. Changing `Date` is a change to existing code.
- **Cut-off times.** A payment after 17:00 in New York is the next
  business day's. That is a question about an instant in a zone, above
  `Day`, and not in these steps.
- **`d + 1`.** docs/operators.md proposes a scalar for a type (#12);
  if `Day` took `int` as its scalar, `d + 1` would be written and
  `a + b` still refused.
- **Bus/252**, Brazil's convention, counts business days over 252, and
  so needs a calendar: it would be `daycount.bus_252(start, end, cal)`
  in daycount, which would then import business.
