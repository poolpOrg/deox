struct Money {
    cents: i64
}

fn (a: Money) add(b: Money) -> Money { return Money{ cents: a.cents + b.cents } }

fn (a: Money) neg() -> Money { return Money{ cents: -a.cents } }

fn (m: Money) format() -> string { return f"{m.cents / 100}.{m.cents % 100:02}" }

enum Order {
    Open(items: int, total: Money)
    Paid(total: Money)
    Cancelled
}

fn describe(code: int) -> string {
    return match code {
        200               => "ok"
        n @ 300..=399     => f"redirect {n}"
        n if n % 100 == 0 => f"round {n}"
        _                 => "other"
    }
}

fn add_item(o: inout Order, price: Money) {
    match inout o {
        Open(items, total) => {
            items += 1
            total += price
        }
        Paid(_)            => { }
        Cancelled          => o = Order.Open(items: 1, total: price.copy())
    }
}

fn main() {
    print(f"{describe(200)}, {describe(302)}, {describe(500)}, {describe(418)}")

    let coffee = Money{ cents: 350 }
    let tip = Money{ cents: 50 }
    print(f"{coffee + tip} and back: {coffee + tip + -tip}")

    var order = Order.Cancelled
    add_item(&order, coffee)
    add_item(&order, tip)
    if let Open(items, total) = order {
        print(f"{items} items, {total}")
    }
    print(f"an i8 holds {i8.min} to {i8.max}")
}
