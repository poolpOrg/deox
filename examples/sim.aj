// sim: a discrete-event simulation of a shop with several tills.
//
//   sim [-tills N] [-customers N] [-seed N] [-gap SECONDS] [-v]
//   sim selftest        a small shop traced event by event, then a busy one
//
// Customers arrive at random intervals averaging the gap, each with a
// basket, and join the shortest line. A till takes twenty seconds per
// customer and four per item, give or take. Nothing happens between
// events, so the clock jumps from one to the next: the events wait in
// a heap ordered by time, then by the order they were scheduled in,
// and handling one schedules those that follow from it. The random
// numbers come from a generator written here, so a seed always gives
// the same day.
import "flag"
import "os"
import "strings"
import "time"

// Rng is splitmix64.
struct Rng {
    state: u64
}

fn (r: inout Rng) next() -> u64 {
    r.state = u64.wrapping_add(r.state, 0x9e3779b97f4a7c15)
    var z = r.state
    z = u64.wrapping_mul(z ^ (z >> 30), 0xbf58476d1ce4e5b9)
    z = u64.wrapping_mul(z ^ (z >> 27), 0x94d049bb133111eb)
    return z ^ (z >> 31)
}

// between is a number from lo to hi, both included.
fn (r: inout Rng) between(lo: int, hi: int) -> int {
    return lo + int(r.next() % u64(hi - lo + 1))
}

struct Customer {
    id: int
    arrived: time.Duration
    basket: List[int]  // the price of each item, in pence
}

enum Event {
    Arrive(Customer)
    Finish(till: size, customer: Customer, took: time.Duration)
}

struct Till {
    line: Deque[Customer]
    busy: bool
}

struct TillStats {
    served: int
    busy: time.Duration
    takings: int
    longest: size  // the longest its line ever was
}

struct Config {
    tills: size
    customers: int
    seed: u64
    gap: int  // mean seconds between arrivals
    verbose: bool
}

struct Shop {
    cfg: Config
    rng: Rng
    events: Heap[(time.Duration, u64, Event)]
    seq: u64
    now: time.Duration  // since the doors opened
    opened: time.Date
    tills: List[Till]
    stats: OrderedMap[size, TillStats]
    waits: List[time.Duration]
    made: int
}

// The heap holds each event with its time and the order it was
// scheduled in; sooner is the heap's order.
fn sooner(a: (time.Duration, u64, Event), b: (time.Duration, u64, Event)) -> bool {
    return match (a, b) {
        ((at_a, seq_a, _), (at_b, seq_b, _)) => at_a < at_b || (at_a == at_b && seq_a < seq_b)
    }
}

fn open_shop(cfg: own Config) -> Shop {
    var tills = List[Till]()
    var stats = ordered_map[size, TillStats]()
    for i in 0..cfg.tills {
        tills.push(Till{ line: Deque[Customer](), busy: false })
        stats.insert(i + 1, TillStats{ served: 0, busy: time.seconds(0), takings: 0, longest: 0 })
    }
    let events = heap(sooner)
    let seed = cfg.seed
    return Shop{ cfg: cfg, rng: Rng{ state: seed }, events: events, seq: 0, now: time.seconds(0), opened: time.datetime(2026, 11, 19, 9, 0, 0), tills: tills, stats: stats, waits: List[time.Duration](), made: 0 }
}

fn (s: inout Shop) schedule(after: time.Duration, event: own Event) {
    s.seq += 1
    s.events.push((s.now + after, s.seq, event))
}

fn (s: Shop) clock() -> string {
    let d = s.opened.add(s.now)
    return f"{d.hour:02}:{d.minute:02}:{d.second:02}"
}

fn (s: Shop) log(what: string) {
    if s.cfg.verbose { print(f"{s.clock()}  {what}") }
}

// next_arrival schedules the next customer through the door, if any
// are still to come.
fn (s: inout Shop) next_arrival() {
    if s.made >= s.cfg.customers { return }
    s.made += 1
    let gap = time.seconds(s.rng.between(1, 2 * s.cfg.gap - 1))
    var basket = List[int]()
    for _ in 0..s.rng.between(1, 30) { basket.push(s.rng.between(20, 1500)) }
    let c = Customer{ id: s.made, arrived: s.now + gap, basket: basket }
    s.schedule(gap, Event.Arrive(c))
}

// shortest is the till a customer joins: an idle one if there is one,
// else the shortest line, the lowest number among equals.
fn (s: Shop) shortest() -> size {
    var best: size = 0
    var best_len = s.tills.len() * 1000000
    for i in 0..s.tills.len() {
        let t = s.tills.get(i) or continue
        let n = if t.busy { t.line.len() + 1 } else { 0 }
        if n < best_len {
            best = i
            best_len = n
        }
    }
    return best
}

fn (s: inout Shop) serve(till: size, c: own Customer) {
    s.waits.push(s.now - c.arrived)
    let took = time.seconds(20 + 4 * int(c.basket.len()) + s.rng.between(0, 20))
    s.tills[till].busy = true
    s.log(f"till {till + 1} starts on customer {c.id}: {c.basket.len()} items, {took}")
    s.schedule(took, Event.Finish(till: till, customer: c, took: took))
}

fn (s: inout Shop) arrive(c: own Customer) {
    let till = s.shortest()
    if !s.tills[till].busy {
        s.log(f"customer {c.id} arrives, till {till + 1} is free")
        s.serve(till, c)
    } else {
        s.log(f"customer {c.id} arrives, waits at till {till + 1} behind {s.tills[till].line.len()}")
        s.tills[till].line.push_back(c)
        let waiting = s.tills[till].line.len()
        let known = s.stats.update(till + 1, fn(st) {
            if waiting > st.longest { st.longest = waiting }
        })
        if !known { panic("sim: no such till") }
    }
    s.next_arrival()
}

fn (s: inout Shop) finish(till: size, c: own Customer, took: time.Duration) {
    var paid = 0
    for price in c.basket { paid += price }
    let known = s.stats.update(till + 1, fn(st) {
        st.served += 1
        st.busy += took
        st.takings += paid
    })
    if !known { panic("sim: no such till") }
    s.log(f"customer {c.id} pays {money(paid)} at till {till + 1} and leaves")
    match s.tills[till].line.pop_front() {
        Some(next) => s.serve(till, next)
        None       => { s.tills[till].busy = false }
    }
}

fn (s: inout Shop) run() {
    s.next_arrival()
    while let Some((at, _, event)) = s.events.pop() {
        s.now = at
        match own event {
            Arrive(c)             => s.arrive(c)
            Finish(till, c, took) => s.finish(till, c, took)
        }
    }
}

fn money(pence: int) -> string {
    return f"{pence / 100}.{pence % 100:02}"
}

// histogram draws one bar per band of waiting time, the longest bar
// forty wide.
fn histogram(waits: List[time.Duration]) {
    let edges = [0, 30, 60, 120, 300, 600]
    var counts = [7]size{}
    for w in waits {
        var band: size = 0
        while band < edges.len() && w > time.seconds(edges[band]) { band += 1 }
        counts[band] += 1
    }
    var most: size = 1
    for n in counts {
        if n > most { most = n }
    }
    for i in 0..counts.len() {
        let label = if i == 0 { "no wait".copy() }
        else if i == edges.len() { f"over {time.seconds(edges[i - 1])}" }
        else { f"up to {time.seconds(edges[i])}" }
        let bar = strings.repeat("#", (counts[i] * 40 + most - 1) / most)
        print(f"  {label:-10} {counts[i]:4} {bar}")
    }
}

fn (s: Shop) report() {
    let c = s.cfg
    print(f"{c.tills} tills, {c.customers} customers about {time.seconds(c.gap)} apart, seed {c.seed}")
    print(f"  doors opened {s.opened}, last customer left at {s.clock()} after {s.now}")
    var total = 0
    let day = s.now
    s.stats.each(fn(number, st) {
        total += st.takings
        let share = if day > time.seconds(0) { int(st.busy) * 100 / int(day) } else { 0 }
        print(f"  till {number}: served {st.served:3}, busy {share:3}%, longest line {st.longest}, took {money(st.takings)}")
    })
    print(f"  takings {money(total)}")
    var sorted = s.waits.copy()
    sorted.sort(fn(a, b) => a < b)
    var sum = time.seconds(0)
    var waited = 0
    for w in sorted {
        sum += w
        if w > time.seconds(0) { waited += 1 }
    }
    let n = sorted.len()
    if n == 0 { return }
    let mean = time.Duration(int(sum) / int(n))
    print(f"  waited: {waited} of {n}; mean {mean}, median {sorted[n / 2]}, nine in ten under {sorted[n * 9 / 10]}, longest {sorted[n - 1]}")
    histogram(sorted)
}

fn simulate(cfg: own Config) {
    var shop = open_shop(cfg)
    shop.run()
    shop.report()
}

fn main() {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        simulate(Config{ tills: 2, customers: 8, seed: 7, gap: 40, verbose: true })
        print("")
        simulate(Config{ tills: 4, customers: 500, seed: 2026, gap: 25, verbose: false })
        print("")
        simulate(Config{ tills: 3, customers: 500, seed: 2026, gap: 25, verbose: false })
        return
    }
    var flags = flag.set("sim", "a shop with several tills, simulated event by event")
    flags.int("tills", "t", 3, "number of tills")
    flags.int("customers", "c", 100, "number of customers")
    flags.int("seed", "s", 1, "seed of the random numbers")
    flags.int("gap", "g", 30, "mean seconds between arrivals")
    flags.bool("verbose", "v", "print every event")
    flags.parse_or_exit(args)
    let tills = flags.get_int("tills")
    let customers = flags.get_int("customers")
    let gap = flags.get_int("gap")
    if tills < 1 || tills > 100 || customers < 0 || customers > 1000000 || gap < 1 || gap > 86400 || flags.get_int("seed") < 0 {
        eprint("sim: need 1 to 100 tills, up to a million customers, a gap of 1 to 86400 seconds, a seed of 0 or more")
        os.exit(2)
    }
    simulate(Config{ tills: size(tills), customers: customers, seed: u64(flags.get_int("seed")), gap: gap, verbose: flags.get_bool("verbose") })
}
