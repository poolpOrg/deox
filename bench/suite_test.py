"""Tests of bench/suite.py's rounds and its rule for noisy benchmarks,
with a fake runner: nothing is built or run. bench/suite_test.go runs
this file."""
import os
import sys
import unittest

sys.dont_write_bytecode = True  # no __pycache__ beside the suite
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import suite  # noqa: E402


class FakeRunner:
    """Gives each cell's times in turn from a table, and records the order
    the cells were run in. A None in a table is a run over the limit."""

    def __init__(self, table):
        self.table = {cell: list(times) for cell, times in table.items()}
        self.order = []

    def __call__(self, cell):
        self.order.append(cell)
        times = self.table[cell]
        return times.pop(0) if len(times) > 1 else times[0]


class Spread(unittest.TestCase):
    def test_spread(self):
        self.assertEqual(suite.spread([1.0, 1.0, 1.0]), 0.0)
        self.assertAlmostEqual(suite.spread([0.1, 0.2, 0.3]), 1.0)


class Noisy(unittest.TestCase):
    def test_threshold(self):
        samples = {
            ("a", "c"): [1.0, 1.05, 1.1],  # 9.5%: not noisy
            ("a", "deox"): [1.0, 1.0, 1.0],
            ("b", "c"): [1.0, 1.0, 1.0],
            ("b", "llvm"): [1.0, 1.3, 1.0],  # 30%: b is noisy
            ("c", "c"): [1.0, 1.16, 1.0],  # 16%: just over
            ("d", "c"): [1.0, 1.14, 1.0],  # 14%: just under
        }
        self.assertEqual(suite.noisy_benchmarks(samples, 0.15), ["b", "c"])

    def test_one_run_is_not_noisy(self):
        self.assertEqual(suite.noisy_benchmarks({("a", "c"): [5.0]}, 0.15), [])


class Rounds(unittest.TestCase):
    def test_interleaved_and_rotated(self):
        cells = [("a", "c"), ("a", "deox"), ("b", "c")]
        run = FakeRunner({c: [1.0] for c in cells})
        samples, timed_out = {}, set()
        suite.rounds(cells, 3, run, samples, timed_out)
        self.assertEqual(run.order, [
            ("a", "c"), ("a", "deox"), ("b", "c"),
            ("a", "deox"), ("b", "c"), ("a", "c"),
            ("b", "c"), ("a", "c"), ("a", "deox"),
        ])
        self.assertEqual({c: len(t) for c, t in samples.items()}, {c: 3 for c in cells})
        self.assertEqual(timed_out, set())

    def test_timeout_stops_the_cell(self):
        cells = [("a", "c"), ("a", "deox")]
        run = FakeRunner({("a", "c"): [1.0], ("a", "deox"): [1.0, None, 1.0]})
        samples, timed_out = {}, set()
        suite.rounds(cells, 4, run, samples, timed_out)
        self.assertEqual(timed_out, {("a", "deox")})
        self.assertEqual(len(samples[("a", "deox")]), 1)
        self.assertEqual(len(samples[("a", "c")]), 4)
        self.assertEqual(run.order.count(("a", "deox")), 2)


class MeasureAll(unittest.TestCase):
    def test_extra_rounds_for_every_language_of_a_noisy_benchmark(self):
        # tasks' deox column has two modes; its other columns and
        # hashmap's are steady. Every column of tasks gets the extra
        # rounds, so its ratios stay paired; hashmap gets none.
        cells = [("tasks", "c"), ("tasks", "deox"), ("hashmap", "c"), ("hashmap", "deox")]
        run = FakeRunner({
            ("tasks", "c"): [1.0],
            ("tasks", "deox"): [0.3, 0.7, 0.3, 0.3, 0.7] * 4,
            ("hashmap", "c"): [0.2],
            ("hashmap", "deox"): [0.2],
        })
        samples, timed_out, noisy = suite.measure_all(cells, 5, run, extra=10, threshold=0.15)
        self.assertEqual(noisy, ["tasks"])
        self.assertEqual({c: len(t) for c, t in samples.items()}, {
            ("tasks", "c"): 15, ("tasks", "deox"): 15,
            ("hashmap", "c"): 5, ("hashmap", "deox"): 5,
        })
        # The extra rounds are interleaved too, tasks' two columns in turn.
        extra = run.order[20:]
        self.assertEqual(extra[:4], [("tasks", "c"), ("tasks", "deox"), ("tasks", "deox"), ("tasks", "c")])

    def test_nothing_noisy_runs_nothing_more(self):
        cells = [("a", "c")]
        run = FakeRunner({("a", "c"): [1.0]})
        samples, timed_out, noisy = suite.measure_all(cells, 5, run, extra=10, threshold=0.15)
        self.assertEqual(noisy, [])
        self.assertEqual(len(run.order), 5)


if __name__ == "__main__":
    unittest.main()
