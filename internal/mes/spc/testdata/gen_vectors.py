#!/usr/bin/env python3
"""Reference values for internal/mes/spc, computed independently of the Go
code with Python's statistics and math modules.

    python3 -I internal/mes/spc/testdata/gen_vectors.py > internal/mes/spc/testdata/vectors.json

The only shared input is the d2/d3 table (ASTM E2587); c4 comes from
math.gamma, means and standard deviations from statistics, the run rules
from a separate implementation written the plain way (per rule, per window).
"""
import json
import math
import random
import statistics as st
import sys

D2 = {2: 1.128, 3: 1.693, 4: 2.059, 5: 2.326, 6: 2.534, 7: 2.704, 8: 2.847, 9: 2.970, 10: 3.078,
      11: 3.173, 12: 3.258, 13: 3.336, 14: 3.407, 15: 3.472, 16: 3.532, 17: 3.588, 18: 3.640,
      19: 3.689, 20: 3.735, 21: 3.778, 22: 3.819, 23: 3.858, 24: 3.895, 25: 3.931}
D3 = {2: 0.853, 3: 0.888, 4: 0.880, 5: 0.864, 6: 0.848, 7: 0.833, 8: 0.820, 9: 0.808, 10: 0.797,
      11: 0.787, 12: 0.778, 13: 0.770, 14: 0.763, 15: 0.756, 16: 0.750, 17: 0.744, 18: 0.739,
      19: 0.734, 20: 0.729, 21: 0.724, 22: 0.720, 23: 0.716, 24: 0.712, 25: 0.708}


def c4(n):
    return math.sqrt(2.0 / (n - 1)) * math.gamma(n / 2.0) / math.gamma((n - 1) / 2.0)


def factors(n):
    a2 = 3 / (D2[n] * math.sqrt(n))
    d3f = max(0.0, 1 - 3 * D3[n] / D2[n])
    d4f = 1 + 3 * D3[n] / D2[n]
    c = c4(n)
    a3 = 3 / (c * math.sqrt(n))
    b3 = max(0.0, 1 - 3 * math.sqrt(1 - c * c) / c)
    b4 = 1 + 3 * math.sqrt(1 - c * c) / c
    return {"n": n, "A2": a2, "D3": d3f, "D4": d4f, "A3": a3, "B3": b3, "B4": b4, "c4": c, "d2": D2[n]}


def xbar_r(subs):
    n = len(subs[0])
    xbb = st.mean(st.mean(s) for s in subs)
    rbar = st.mean(max(s) - min(s) for s in subs)
    f = factors(n)
    return {"cl": xbb, "ucl": xbb + f["A2"] * rbar, "lcl": xbb - f["A2"] * rbar,
            "disp_cl": rbar, "disp_ucl": f["D4"] * rbar, "disp_lcl": f["D3"] * rbar,
            "sigma_within": rbar / D2[n]}


def xbar_s(subs):
    n = len(subs[0])
    xbb = st.mean(st.mean(s) for s in subs)
    sbar = st.mean(st.stdev(s) for s in subs)
    f = factors(n)
    return {"cl": xbb, "ucl": xbb + f["A3"] * sbar, "lcl": xbb - f["A3"] * sbar,
            "disp_cl": sbar, "disp_ucl": f["B4"] * sbar, "disp_lcl": f["B3"] * sbar,
            "sigma_within": sbar / c4(n)}


def imr(xs):
    mr = [abs(b - a) for a, b in zip(xs, xs[1:])]
    mrbar = st.mean(mr)
    sigma = mrbar / D2[2]
    xb = st.mean(xs)
    return {"cl": xb, "ucl": xb + 3 * sigma, "lcl": xb - 3 * sigma, "disp_cl": mrbar,
            "disp_ucl": (1 + 3 * D3[2] / D2[2]) * mrbar, "disp_lcl": 0.0, "sigma_within": sigma}


def p_chart(sizes, defectives):
    pbar = sum(defectives) / sum(sizes)
    nbar = sum(sizes) / len(sizes)
    sig = math.sqrt(pbar * (1 - pbar) / nbar)
    per_point = [[min(1, pbar + 3 * math.sqrt(pbar * (1 - pbar) / n)),
                  max(0, pbar - 3 * math.sqrt(pbar * (1 - pbar) / n))] for n in sizes]
    return {"cl": pbar, "ucl": min(1, pbar + 3 * sig), "lcl": max(0, pbar - 3 * sig), "points": per_point}


def np_chart(n, defectives):
    pbar = sum(defectives) / (n * len(defectives))
    cl = n * pbar
    sig = math.sqrt(n * pbar * (1 - pbar))
    return {"cl": cl, "ucl": cl + 3 * sig, "lcl": max(0, cl - 3 * sig)}


def c_chart(counts):
    cbar = st.mean(counts)
    return {"cl": cbar, "ucl": cbar + 3 * math.sqrt(cbar), "lcl": max(0, cbar - 3 * math.sqrt(cbar))}


def capability(values, sigma_within, lsl, usl):
    mu = st.mean(values)
    so = st.stdev(values)
    return {"mean": mu, "sigma_overall": so,
            "cp": (usl - lsl) / (6 * sigma_within), "cpk": min(usl - mu, mu - lsl) / (3 * sigma_within),
            "pp": (usl - lsl) / (6 * so), "ppk": min(usl - mu, mu - lsl) / (3 * so)}


def window(z, i, n):
    return z[i - n + 1:i + 1] if i + 1 >= n else None


def rule_hits(z, rule, run2=9):
    """The points that complete a broken rule, written per rule."""
    hits = []
    for i in range(len(z)):
        ok = False
        if rule == 1:
            ok = abs(z[i]) > 3
        elif rule == 2:
            w = window(z, i, run2)
            ok = w is not None and (all(v > 0 for v in w) or all(v < 0 for v in w))
        elif rule == 3:
            w = window(z, i, 6)
            ok = w is not None and (all(b > a for a, b in zip(w, w[1:])) or all(b < a for a, b in zip(w, w[1:])))
        elif rule == 4:
            w = window(z, i, 14)
            if w is not None:
                d = [b - a for a, b in zip(w, w[1:])]
                ok = all(x != 0 for x in d) and all((x > 0) != (y > 0) for x, y in zip(d, d[1:]))
        elif rule == 5:
            w = window(z, i, 3)
            ok = w is not None and ((z[i] > 2 and sum(v > 2 for v in w) >= 2) or
                                    (z[i] < -2 and sum(v < -2 for v in w) >= 2))
        elif rule == 6:
            w = window(z, i, 5)
            ok = w is not None and ((z[i] > 1 and sum(v > 1 for v in w) >= 4) or
                                    (z[i] < -1 and sum(v < -1 for v in w) >= 4))
        elif rule == 7:
            w = window(z, i, 15)
            ok = w is not None and all(-1 <= v <= 1 for v in w)
        elif rule == 8:
            w = window(z, i, 8)
            ok = w is not None and all(abs(v) > 1 for v in w)
        if ok:
            hits.append(i)
    return hits


def main():
    rnd = random.Random(20261207)
    out = {"factors": [factors(n) for n in range(2, 26)]}
    # Published table values (Montgomery, Appendix VI).
    out["published"] = [
        {"n": 2, "A2": 1.880, "D4": 3.267, "A3": 2.659, "B4": 3.267, "c4": 0.7979},
        {"n": 5, "A2": 0.577, "D4": 2.114, "A3": 1.427, "B4": 2.089, "c4": 0.9400},
        {"n": 10, "A2": 0.308, "D3": 0.223, "D4": 1.777, "A3": 0.975, "B3": 0.284, "B4": 1.716, "c4": 0.9727},
        {"n": 25, "A2": 0.153, "D3": 0.459, "D4": 1.541, "A3": 0.606, "B3": 0.565, "B4": 1.435, "c4": 0.9896},
    ]
    subs5 = [[round(rnd.gauss(10.0, 0.2), 4) for _ in range(5)] for _ in range(25)]
    out["xbar_r"] = {"n": 5, "subgroups": subs5, "limits": xbar_r(subs5)}
    subs10 = [[round(rnd.gauss(50.0, 1.5), 4) for _ in range(10)] for _ in range(20)]
    out["xbar_s"] = {"n": 10, "subgroups": subs10, "limits": xbar_s(subs10)}
    xs = [round(rnd.gauss(100.0, 2.0), 3) for _ in range(30)]
    out["imr"] = {"values": xs, "limits": imr(xs)}
    sizes = [rnd.randint(80, 120) for _ in range(20)]
    defs = [rnd.randint(0, 9) for _ in range(20)]
    out["p"] = {"sizes": sizes, "defectives": defs, "limits": p_chart(sizes, defs)}
    defs_np = [rnd.randint(0, 8) for _ in range(20)]
    out["np"] = {"n": 100, "defectives": defs_np, "limits": np_chart(100, defs_np)}
    counts = [rnd.randint(2, 15) for _ in range(25)]
    out["c"] = {"counts": counts, "limits": c_chart(counts)}
    allv = [v for s in subs5 for v in s]
    sw = out["xbar_r"]["limits"]["sigma_within"]
    out["capability"] = {"lsl": 9.4, "usl": 10.8, "values": allv, "sigma_within": sw,
                         "result": capability(allv, sw, 9.4, 10.8)}
    # A scripted sequence that breaks each rule somewhere, then noise.
    z = [0.3, -0.2, 0.5, -0.4, 3.4, 0.1,
         0.5, 0.6, 0.2, 0.9, 0.4, 0.3, 0.8, 0.1, 0.7,
         -0.5, -0.3, -0.1, 0.2, 0.4, 0.6, 0.9,
         2.5, 0.1, 2.3,
         1.5, 1.2, 0.3, 1.8, 1.1,
         -1.5, 1.4, -1.6, 1.2, -1.3, 1.7, -1.2, 1.9]
    z += [0.5 if k % 2 == 0 else -0.5 for k in range(14)] + [0.1, -0.2, 0.3]
    z += [round(rnd.gauss(0, 1.2), 3) for _ in range(60)]
    out["rules"] = {"z": z, "nelson": {str(r): rule_hits(z, r) for r in range(1, 9)},
                    "we_rule2": rule_hits(z, 2, 8)}
    json.dump(out, sys.stdout, indent=1)
    sys.stdout.write("\n")


main()
