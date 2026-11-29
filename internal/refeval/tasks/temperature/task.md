# Units as distinct types

Write one file, `temperature.dx`, a package with two distinct named
types over `f64`, so that one cannot be passed where the other is
wanted:

```
pub type Celsius = f64
pub type Fahrenheit = f64

pub fn to_fahrenheit(c: Celsius) -> Fahrenheit
pub fn to_celsius(f: Fahrenheit) -> Celsius
pub fn mean(xs: []Celsius) -> Option[Celsius]   // None when empty
pub fn describe(c: Celsius) -> string           // "freezing" below 0, "cold" below 10, "mild" below 20, "warm" below 30, else "hot"
```
