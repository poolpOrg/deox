#!/usr/bin/env python3
"""Evaluate the export fixture with openqasm3[parser]==1.0.2.

Usage: python scripts/qasm_vectors.py std/quantum/qasm/testdata/export.qasm
No deox implementation is imported. Output is real/imaginary amplitude pairs.
"""
import cmath
import math
import sys
from openqasm3 import ast, parser


def number(expr):
    if isinstance(expr, (ast.IntegerLiteral, ast.FloatLiteral)):
        return expr.value
    if isinstance(expr, ast.UnaryExpression) and expr.op.name == '-':
        return -number(expr.expression)
    raise ValueError(f'unsupported expression: {type(expr).__name__}')


def evaluate(source):
    program = parser.parse(source)
    assert program.version == '3.0'
    state = None
    for stmt in program.statements:
        if isinstance(stmt, ast.Include):
            assert stmt.filename == 'stdgates.inc'
            continue
        if isinstance(stmt, ast.QubitDeclaration):
            assert state is None and stmt.qubit.name == 'q'
            state = [1 + 0j] + [0j] * ((1 << number(stmt.size)) - 1)
            continue
        assert isinstance(stmt, (ast.QuantumGate, ast.QuantumPhase))
        controls = 0
        for mod in stmt.modifiers:
            assert mod.modifier.name == 'ctrl'
            controls += number(mod.argument) if mod.argument else 1
        wires = []
        for q in stmt.qubits:
            assert q.name.name == 'q' and len(q.indices) == 1
            wires.append(number(q.indices[0][0]))
        mask = sum(1 << wire for wire in wires[:controls])
        if isinstance(stmt, ast.QuantumPhase):
            assert len(wires) == controls
            phase = cmath.exp(1j * number(stmt.argument))
            for i in range(len(state)):
                if i & mask == mask:
                    state[i] *= phase
        else:
            assert stmt.name.name == 'u3' and len(wires) == controls + 1
            theta, phi, lam = map(number, stmt.arguments)
            co, si = math.cos(theta / 2), math.sin(theta / 2)
            a, b = co, -cmath.exp(1j * lam) * si
            c, d = cmath.exp(1j * phi) * si, cmath.exp(1j * (phi + lam)) * co
            bit = 1 << wires[-1]
            for i in range(len(state)):
                if i & mask == mask and not i & bit:
                    x, y = state[i], state[i | bit]
                    state[i], state[i | bit] = a*x + b*y, c*x + d*y
    return state


if __name__ == '__main__':
    for value in evaluate(open(sys.argv[1]).read()):
        print(f'{value.real:.17g} {value.imag:.17g}')
