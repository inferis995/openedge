"""Energy meters for the acceptance run (docs/modules/ENERGY.md): publishes readings
on the meters' Unified Namespace topics, as a device or a gateway with its
own clock would (each value with its timestamp), and prints what the energy
pack must find, worked out here on its own: quarter hours, ARERA bands with
Italian holidays and Easter Monday, prices, the unmetered share, degree-days.

    python3 -I metersim.py day CONFIG       yesterday, every quarter hour
    python3 -I metersim.py baseline CONFIG  91 days of a counter and an outdoor temperature
    python3 -I metersim.py live CONFIG      a power, now, after a 0 at the start of the quarter

CONFIG is JSON: broker (host, port, username, password), org, zone, and per
mode the tags as {"id": N, "topic": "uns/…"}. The expectation goes to
standard output as JSON. Needs paho-mqtt.
"""

import datetime as dt
import json
import math
import sys
import time
import zoneinfo

import paho.mqtt.client as mqtt

FIXED_HOLIDAYS = {(1, 1), (1, 6), (4, 25), (5, 1), (6, 2), (8, 15), (11, 1), (12, 8), (12, 25), (12, 26)}


def easter(y):
    a, b, c = y % 19, y // 100, y % 100
    d, e = b // 4, b % 4
    f = (b + 8) // 25
    g = (b - f + 1) // 3
    h = (19 * a + b - d - g + 15) % 30
    i, k = c // 4, c % 4
    l = (32 + 2 * e + 2 * i - h - k) % 7
    m = (a + 11 * h + 22 * l) // 451
    month = (h + l - 7 * m + 114) // 31
    day = (h + l - 7 * m + 114) % 31 + 1
    return dt.date(y, month, day)


def arera_band(local):
    """F1/F2/F3 of a local time (ARERA: F1 Mon–Fri 08–19, F2 Mon–Fri 07–08
    and 19–23 and Saturday 07–23, F3 the rest, Sundays and holidays)."""
    d = local.date()
    if (d.month, d.day) in FIXED_HOLIDAYS or d == easter(d.year) + dt.timedelta(days=1) or d.isoweekday() == 7:
        return "F3"
    h = local.hour
    if d.isoweekday() <= 5:
        if 8 <= h < 19:
            return "F1"
        if h == 7 or 19 <= h < 23:
            return "F2"
        return "F3"
    return "F2" if 7 <= h < 23 else "F3"


class Broker:
    def __init__(self, cfg):
        try:
            self.c = mqtt.Client(mqtt.CallbackAPIVersion.VERSION2, client_id="metersim")
        except AttributeError:
            self.c = mqtt.Client(client_id="metersim")
        b = cfg["broker"]
        self.c.username_pw_set(b["username"], b["password"])
        self.c.connect(b.get("host", "127.0.0.1"), int(b.get("port", 1883)))
        self.c.loop_start()
        self.org = cfg["org"]

    def pub(self, tag, value, when):
        payload = json.dumps({"tag_id": tag["id"], "org_id": self.org, "v": value,
                              "ts": int(when.timestamp() * 1000), "q": 0})
        self.c.publish(tag["topic"], payload, qos=1).wait_for_publish(10)

    def close(self):
        self.c.loop_stop()
        self.c.disconnect()


def quarters(day, zone):
    """The quarter hours of a local day, as (start, end) aware datetimes:
    92, 96 or 100 of them."""
    start = dt.datetime.combine(day, dt.time(0), zone).astimezone(dt.timezone.utc)
    end = dt.datetime.combine(day + dt.timedelta(days=1), dt.time(0), zone).astimezone(dt.timezone.utc)
    t = start
    while t < end:
        yield t, t + dt.timedelta(minutes=15)
        t += dt.timedelta(minutes=15)


def run_day(cfg):
    """Yesterday, a quarter hour at a time: a main counter, two lines on
    counters, an HVAC on a power, and 2 kWh a quarter nobody meters. Each
    counter is read one second before the quarter ends (the meter's end of
    period record), the power holds for its quarter."""
    zone = zoneinfo.ZoneInfo(cfg["zone"])
    today = dt.datetime.now(zone).date()
    day = today - dt.timedelta(days=1)
    tags = cfg["tags"]
    prices, fixed = cfg["prices"], cfg["fixed"]
    counters = {"main": 100000.0, "line1": 20000.0, "line2": 30000.0}
    first = dt.datetime.combine(day, dt.time(0), zone) - dt.timedelta(seconds=1)
    readings = [(k, counters[k], first) for k in counters]
    exp = {k: {"F1": 0.0, "F2": 0.0, "F3": 0.0} for k in ("main", "line1", "line2", "hvac", "unmetered")}
    n = 0
    for qs, qe in quarters(day, zone):
        local = qs.astimezone(zone)
        band = arera_band(local)
        l1 = 5.0 if 6 <= local.hour < 22 else 1.25
        l2 = 3.0
        hvac_kw = 40.0 if 8 <= local.hour < 18 else 10.0
        hv = hvac_kw * 0.25
        un = 2.0
        main = l1 + l2 + hv + un
        for k, q in (("main", main), ("line1", l1), ("line2", l2), ("hvac", hv), ("unmetered", un)):
            exp[k][band] += q
        at = qe - dt.timedelta(seconds=1)
        counters["main"] += main
        counters["line1"] += l1
        counters["line2"] += l2
        readings += [("main", counters["main"], at), ("line1", counters["line1"], at), ("line2", counters["line2"], at),
                     ("hvac", hvac_kw, at)]
        n += 1
    br = Broker(cfg)
    for k, v, at in readings:
        br.pub(tags[k], v, at)
    br.close()
    out = {"day": day.isoformat(), "quarters": n, "readings": {k: sum(1 for r in readings if r[0] == k) for k in tags}}
    for k, bands in exp.items():
        cost = {b: q * (prices[b] + fixed) for b, q in bands.items()}
        out[k] = {"total": sum(bands.values()), "bands": bands, "cost": cost, "cost_total": sum(cost.values())}
    out["cost_centers"] = {
        "Produzione": {"kwh": out["line1"]["total"] + out["line2"]["total"],
                       "cost": out["line1"]["cost_total"] + out["line2"]["cost_total"]},
        "Servizi": {"kwh": out["hvac"]["total"], "cost": out["hvac"]["cost_total"]},
        "Generale": {"kwh": out["unmetered"]["total"], "cost": out["unmetered"]["cost_total"]},
    }
    return out


def noise(i):
    """A deterministic ±1.5 % that sums to about nothing."""
    return 0.015 * math.sin(i * 2.399963) * math.cos(i * 0.7)


def run_baseline(cfg):
    """91 days ending yesterday: an outdoor temperature four times a day and
    a counter read at the end of each day. Energy = 600 + 30 × HDD(18 °C);
    the last 30 days 10 % less."""
    zone = zoneinfo.ZoneInfo(cfg["zone"])
    today = dt.datetime.now(zone).date()
    days = [today - dt.timedelta(days=k) for k in range(90, 0, -1)]
    tags = cfg["tags"]
    br = Broker(cfg)
    counter = 50000.0
    br.pub(tags["counter"], counter, dt.datetime.combine(days[0], dt.time(0), zone) - dt.timedelta(seconds=1))
    out = {"from": days[0].isoformat(), "to": days[-1].isoformat(), "train_to": days[60].isoformat(), "days": []}
    for i, d in enumerate(days):
        t = 9 + 8 * math.sin(i / 9.0) + 2 * math.cos(i / 3.1)
        for hh, dv in ((3, -2.0), (9, 1.0), (15, 3.0), (21, -2.0)):
            br.pub(tags["temp"], round(t + dv, 4), dt.datetime.combine(d, dt.time(hh), zone))
        hdd = max(0.0, 18 - t)
        e = (600 + 30 * hdd) * (1 + noise(i)) * (0.9 if i >= 60 else 1.0)
        e = round(e, 3)
        counter = round(counter + e, 3)
        br.pub(tags["counter"], counter, dt.datetime.combine(d, dt.time(23, 59, 59), zone))
        out["days"].append({"day": d.isoformat(), "hdd": hdd, "energy": e})
    br.close()
    return out


def run_live(cfg):
    """A power: 0 at the start of the current quarter hour, then the given
    value now and every two seconds for the given time."""
    tag = cfg["tags"]["power"]
    br = Broker(cfg)
    now = dt.datetime.now(dt.timezone.utc)
    q0 = now.replace(minute=now.minute - now.minute % 15, second=0, microsecond=0)
    br.pub(tag, 0.0, q0)
    end = time.time() + cfg.get("seconds", 20)
    first = None
    while time.time() < end:
        t = dt.datetime.now(dt.timezone.utc)
        br.pub(tag, cfg["kw"], t)
        first = first or t
        time.sleep(2)
    br.close()
    return {"quarter_start": q0.isoformat(), "first": first.isoformat()}


if __name__ == "__main__":
    mode, cfg = sys.argv[1], json.loads(sys.argv[2])
    fn = {"day": run_day, "baseline": run_baseline, "live": run_live}[mode]
    print(json.dumps(fn(cfg)))
