# Units of measure

A chapter of the reference (docs/reference.md): what units are for,
their rules, and the errors they raise. Why they are built this way,
and how, is in their design sketch, docs/units.md.

## What they are for

A number can carry a unit, `f64[m/s]`, and the checker then refuses
adding metres to seconds, or kilometres to metres without saying how.
The units are erased before code is generated: an `f64[m/s]` is an
`f64` to the program, to C and to a debugger, so they cost nothing at
run time.

Use them where a mix-up of dimensions or scales is a real bug: physics,
engineering, games, money in two currencies or in cents and euros.

## The rules

- **A unit is declared** at package level: `unit m` is a base unit,
  `unit N = kg * m / s**2` another name for a product, and
  `unit km = 1000 * m` a scaled unit, a type of its own. `std/units/si`
  declares the SI's base units, the common derived ones (`N`, `J`, `W`,
  `Pa`, `Hz`, `V`, ...) and scales (`km`, `g`, `ms`, `h`, ...).
- **A unit is written after a numeric type**, in brackets: `f64[si.m]`,
  `i64[eur_cent]`, `f64[si.m / si.s**2]`.
- **`+`, `-`, `%` and the comparisons** need one unit on both sides.
  **`*` and `/`** combine them: metres over seconds is `m/s`, and a
  unit divided by itself is a plain number.
- **A literal takes the unit it is used with**: beside `+` or a
  comparison, or where a type is wanted, it takes that unit; beside `*`
  or `/` it is a plain scale, so `2.0 * v` keeps `v`'s unit.
- **`x as f64` strips a unit and `x as f64[m]` attaches one**; neither
  changes the number. Changing scale multiplies, and says so:
  `f64[si.m].rescale(trip)` turns kilometres into metres.
- **A function can be generic in a unit**, `fn mean[U: unit](xs:
  []f64[U]) -> f64[U]`: the body is checked once, the unit is inferred
  from the arguments, and the function is compiled once whatever units
  it is called with. A number with a unit is not `numeric`.
- **A library that takes plain numbers takes no unit:** `math.round`
  and `math.sin` take an `f64`, so strip the unit with `as f64` where
  the number is no longer a quantity.
- **Stripping is right when the number is already in the unit its
  reader expects.** `math.sin` reads radians, so an angle in `si.deg`
  is rescaled first, `math.sin(f64[si.rad].rescale(heading) as f64)`:
  the cast alone would pass 90 degrees as 90 radians. The error for a
  scaled unit, `deg` or `km`, names that conversion before the cast.
- `{d}` in an f-string prints the number alone.

## An example

The speed of a sprint, its kinetic energy, a speed limit in km/h
rescaled to m/s, and a mean generic in its unit:

```dx file=code/units_trip.dx
import "math"
import si "units/si"

pub unit kmh = si.km / si.h

fn speed(d: f64[si.m], t: f64[si.s]) -> f64[si.m / si.s] => d / t

fn kinetic(mass: f64[si.kg], v: f64[si.m / si.s]) -> f64[si.J] => 0.5 * mass * v * v

fn mean[U: unit](xs: []f64[U]) -> f64[U] {
    let mut sum: f64[U] = 0.0
    for x in xs {
        sum += x
    }
    return sum / xs.len() as f64
}

fn main() {
    let v = speed(100.0, 9.58)
    println(f"{math.round(v as f64 * 100.0) / 100.0} m/s")
    println(f"{math.round(kinetic(94.0, v) as f64)} J")
    let limit: f64[kmh] = 50.0
    let in_si = f64[si.m / si.s].rescale(limit)
    println(f"{math.round(in_si as f64 * 100.0) / 100.0} m/s")
    let laps: [3]f64[si.s] = [61.0, 59.5, 60.5]
    println(f"{mean(laps[..])} s")
}
```

```text output=code/units_trip.dx
10.44 m/s
5121 J
13.89 m/s
60.3333 s
```

`speed` returns metres per second from metres and seconds, and
`kinetic`'s `0.5 * mass * v * v` is `kg*m**2/s**2`, which is what
`si.J` is.

## Errors

Two dimensions added together, with the difference that a missing
multiplication by a time looks like:

```dx fails=code/units_mixed.dx
import si "units/si"

fn main() {
    let d: f64[si.m] = 100.0
    let t: f64[si.s] = 9.58
    println(f"{d + t}")
}
```

```text error
code/units_mixed.dx:6:18: cannot add f64[m] and f64[s]: the units differ by m/s; + needs one unit on both sides; see docs/chapters/units.md
1 error(s)
```

Two scales of one dimension added without a rescale:

```dx fails=code/units_scale.dx
import si "units/si"

fn main() {
    let run: f64[si.km] = 5.0
    let walk: f64[si.m] = 800.0
    println(f"{run + walk}")
}
```

```text error
code/units_scale.dx:6:20: cannot add f64[km] and f64[m]: 1 m is 0.001 km; rescale one side, f64[km].rescale(x); see docs/chapters/units.md
1 error(s)
```
