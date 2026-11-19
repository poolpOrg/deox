@test fn roots() {
    assert(sqrt(16.0) == 4.0, "sqrt")
    assert(pow(2.0, 10.0) == 1024.0, "pow")
    assert(floor(2.7) == 2.0 && ceil(2.1) == 3.0 && round(2.5) == 3.0, "rounding")
    assert(abs(-1.5) == 1.5 && fmin(1.0, 2.0) == 1.0 && fmax(1.0, 2.0) == 2.0, "abs min max")
    assert(nan() != nan() && inf() > 1.0e308, "nan inf")
    assert(abs(sin(pi)) < 1.0e-15 && cos(0.0) == 1.0, "trig")
    assert(abs(log(e) - 1.0) < 1.0e-15 && exp(0.0) == 1.0 && log2(8.0) == 3.0, "exp log")
    assert(atan2(0.0, 1.0) == 0.0 && tan(0.0) == 0.0, "atan2 tan")
}

@test fn more_float_functions() {
    assert(trunc(-2.7) == -2.0 && abs(cbrt(27.0) - 3.0) < 1.0e-15 && hypot(3.0, 4.0) == 5.0, "trunc, cbrt, hypot")
    assert(abs(asin(1.0) - pi / 2.0) < 1e-12 && abs(acos(1.0)) < 1e-12 && abs(atan(1.0) - pi / 4.0) < 1e-12, "inverse trig")
    assert(abs(sinh(0.0)) < 1e-12 && cosh(0.0) == 1.0 && abs(tanh(0.0)) < 1e-12, "hyperbolic")
    assert(log10(1000.0) == 3.0 && exp2(10.0) == 1024.0, "log10, exp2")
    assert(is_nan(nan()) && !is_nan(1.0) && is_inf(inf()) && is_inf(0.0 - inf()) && !is_inf(1.0), "nan and inf")
    assert(fclamp(5.0, 0.0, 1.0) == 1.0 && fclamp(-1.0, 0.0, 1.0) == 0.0, "fclamp")
}

@test fn integer_helpers() {
    assert(imin(3, -2) == -2 && imax(3, -2) == 3 && iabs(-7) == 7 && clamp(15, 0, 10) == 10, "min, max, abs, clamp")
    assert(gcd(12, 18) == 6 && gcd(-4, 6) == 2 && gcd(0, 5) == 5 && lcm(4, 6) == 12, "gcd and lcm")
    assert(ipow(2, 10) == 1024 && ipow(3, 0) == 1 && ipow(-2, 3) == -8, "ipow")
    assert(popcount(0xFF) == 8 && leading_zeros(1) == 63 && trailing_zeros(8) == 3 && leading_zeros(0) == 64, "bits")
}
