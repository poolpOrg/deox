# Units as distinct types

Write one file, `temperature.dx`, a package with two distinct named
types over `float`, so that one cannot be passed where the other is
wanted:

```
pub type Celsius = float
pub type Fahrenheit = float

pub fn to_fahrenheit(c: Celsius) -> Fahrenheit
pub fn to_celsius(f: Fahrenheit) -> Celsius
pub fn mean(xs: []Celsius) -> Option[Celsius]   // None when empty
pub fn describe(c: Celsius) -> string           // "freezing" below 0, "cold" below 10, "mild" below 20, "warm" below 30, else "hot"
```
