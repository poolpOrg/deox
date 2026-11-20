// A math function gives one result for one argument, whether the
// compiler can see the argument or not (SPEC §4.3): the C compiler does
// not evaluate the call itself, with a rounding of its own.
import "math"
import "os"

// What the optimiser cannot see through: x times the number of the
// program's arguments, which is one.
@noinline fn hidden(x: f64) -> f64 { return x * f64(os.args().len()) }

var bad: int = 0

fn same(name: string, folded: f64, computed: f64) {
    if folded == computed { return }
    print(f"{name}: {folded} with a constant argument, {computed} without")
    bad += 1
}

fn main() {
    same("cbrt 27", math.cbrt(27.0), math.cbrt(hidden(27.0)))
    same("cbrt 0.1", math.cbrt(0.1), math.cbrt(hidden(0.1)))
    same("cbrt 1e10", math.cbrt(1e10), math.cbrt(hidden(1e10)))
    same("cbrt 1e-5", math.cbrt(1e-5), math.cbrt(hidden(1e-5)))
    same("cbrt 5", math.cbrt(5.0), math.cbrt(hidden(5.0)))
    same("sin", math.sin(27.0), math.sin(hidden(27.0)))
    same("sin big", math.sin(123456.789), math.sin(hidden(123456.789)))
    same("cos", math.cos(0.1), math.cos(hidden(0.1)))
    same("tan", math.tan(0.1), math.tan(hidden(0.1)))
    same("tan small", math.tan(1e-5), math.tan(hidden(1e-5)))
    same("asin", math.asin(0.7), math.asin(hidden(0.7)))
    same("acos", math.acos(0.7), math.acos(hidden(0.7)))
    same("atan", math.atan(3.0), math.atan(hidden(3.0)))
    same("atan2", math.atan2(3.0, 7.0), math.atan2(hidden(3.0), hidden(7.0)))
    same("sinh", math.sinh(2.5), math.sinh(hidden(2.5)))
    same("cosh", math.cosh(2.5), math.cosh(hidden(2.5)))
    same("tanh", math.tanh(2.5), math.tanh(hidden(2.5)))
    same("exp", math.exp(27.0), math.exp(hidden(27.0)))
    same("exp 0.7", math.exp(0.7), math.exp(hidden(0.7)))
    same("exp2", math.exp2(2.5), math.exp2(hidden(2.5)))
    same("log", math.log(0.1), math.log(hidden(0.1)))
    same("log2", math.log2(1e10), math.log2(hidden(1e10)))
    same("log10", math.log10(1e10), math.log10(hidden(1e10)))
    same("pow third", math.pow(27.0, 1.0 / 3.0), math.pow(hidden(27.0), hidden(1.0 / 3.0)))
    same("pow half", math.pow(3.0, 0.5), math.pow(hidden(3.0), hidden(0.5)))
    same("pow two", math.pow(3.1, 2.0), math.pow(hidden(3.1), hidden(2.0)))
    same("pow", math.pow(1.7, 9.3), math.pow(hidden(1.7), hidden(9.3)))
    same("hypot", math.hypot(1e10, 3.0), math.hypot(hidden(1e10), hidden(3.0)))
    same("hypot 3 4", math.hypot(3.0, 4.0), math.hypot(hidden(3.0), hidden(4.0)))
    same("sqrt", math.sqrt(123456.789), math.sqrt(hidden(123456.789)))
    same("floor", math.floor(-2.7), math.floor(hidden(-2.7)))
    same("fmod", math.fmod(7.5, 2.0), math.fmod(hidden(7.5), hidden(2.0)))
    print(f"{bad} differ")
}
