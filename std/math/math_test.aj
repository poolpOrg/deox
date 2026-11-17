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
