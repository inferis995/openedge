"""A building as a BACnet/IP device, for the acceptance run of the advanced
buildings phase (test/acceptance/buildings.sh). Built on BACpypes3, an
independent implementation of the protocol.

The device holds:

- an air handling unit run by a small model every half second: the outdoor
  air drifting slowly, a mixing box (return air and outdoor air in the
  proportion of the outdoor damper), a heating coil whose valve the
  controller opens to keep the supply at its 18 °C setpoint, the fan
  following the occupancy, the filter's differential pressure, noise on
  every sensor. Five faults can be injected, each the one fault an FDD rule
  is written for:

    simheat   the cooling valve opens to 40 % while the unit heats
    fannight  the occupancy ends but the fan keeps running
    filter    the filter clogs: 320 Pa
    damper    the damper's position feedback sticks at 0 % (the damper moves)
    flatline  the supply sensor freezes while a cold front moves the outdoor air

- two bays that are booked (BAY1, BAY2): a commandable binary value for the
  climate (a priority array, relinquish default off), the air supply and the
  power supply (running and kW), the bay's availability;
- a lighting circuit and a conveyor line (multi-state values).

    python bldsim.py --address 127.0.0.1:47811 --instance 3001 --control 18085

Control: GET /set?type=…&instance=…&value=… (as bacnetsim.py),
GET /fault?name=filter&on=1, GET /state (the bays' climate commands with
their priority arrays, the faults on).
"""

import argparse
import asyncio
import json
import math
import random
import time
from urllib.parse import parse_qs, urlparse

from bacpypes3.app import Application
from bacpypes3.basetypes import EngineeringUnits, StatusFlags
from bacpypes3.local.analog import AnalogInputObject, AnalogValueObject
from bacpypes3.local.binary import BinaryInputObject, BinaryValueObject, BinaryValueObjectCmd
from bacpypes3.local.device import DeviceObject
from bacpypes3.local.multistate import MultiStateValueObject
from bacpypes3.local.networkport import NetworkPortObject
from bacpypes3.primitivedata import ObjectIdentifier

FLAGS = StatusFlags([0, 0, 0, 0])


def ai(inst, name, value, units, cls=AnalogInputObject):
    return cls(objectIdentifier=("analog-input" if cls is AnalogInputObject else "analog-value", inst), objectName=name,
               presentValue=value, units=units, statusFlags=FLAGS, covIncrement=0.01)


def build(instance, address):
    deg, pct, pa, kw = (EngineeringUnits.degreesCelsius, EngineeringUnits.percent, EngineeringUnits.pascals,
                        EngineeringUnits.kilowatts)
    objects = [
        DeviceObject(objectIdentifier=("device", instance), objectName="BLD-SIM", vendorIdentifier=999,
                     vendorName="OpenEdge acceptance", modelName="Building simulator"),
        NetworkPortObject(address, objectIdentifier=("network-port", 1), objectName="NetworkPort-1"),
        ai(1, "AHU02'TSu", 18.0, deg),
        ai(2, "AHU02'TOa", 6.0, deg),
        ai(3, "AHU02'TRa", 21.0, deg),
        ai(4, "AHU02'TMi", 16.5, deg),
        ai(5, "AHU02'DpFlt", 120.0, pa),
        ai(6, "AHU02'DmpOa'Fb", 30.0, pct),
        ai(1, "AHU02'TSuSp", 18.0, deg, AnalogValueObject),
        ai(2, "AHU02'VlvHcl", 10.0, pct, AnalogValueObject),
        ai(3, "AHU02'VlvCcl", 0.0, pct, AnalogValueObject),
        ai(4, "AHU02'DmpOa", 30.0, pct, AnalogValueObject),
        BinaryInputObject(objectIdentifier=("binary-input", 1), objectName="AHU02'FanSu'Fb", presentValue="active", statusFlags=FLAGS),
        BinaryValueObject(objectIdentifier=("binary-value", 1), objectName="AHU02'Occ", presentValue="active", statusFlags=FLAGS),
        MultiStateValueObject(objectIdentifier=("multi-state-value", 10), objectName="LIGHT'C1", presentValue=1, numberOfStates=3,
                              stateText=["In servizio", "Livello ridotto", "Guasto circuito"], statusFlags=FLAGS),
        MultiStateValueObject(objectIdentifier=("multi-state-value", 11), objectName="CONV'L1", presentValue=1, numberOfStates=3,
                              stateText=["In marcia", "Ferma", "Inceppamento"], statusFlags=FLAGS),
    ]
    for b in (1, 2):
        objects += [
            BinaryValueObjectCmd(objectIdentifier=("binary-value", 10 + b), objectName=f"BAY{b}'Hvac'Cmd", presentValue="inactive",
                                 relinquishDefault="inactive", statusFlags=FLAGS),
            BinaryInputObject(objectIdentifier=("binary-input", 10 + b), objectName=f"BAY{b}'Air'Run", presentValue="inactive", statusFlags=FLAGS),
            ai(20 + b, f"BAY{b}'Air'Kw", 0.0, kw),
            BinaryInputObject(objectIdentifier=("binary-input", 20 + b), objectName=f"BAY{b}'Pwr'Run", presentValue="inactive", statusFlags=FLAGS),
            ai(30 + b, f"BAY{b}'Pwr'Kw", 0.0, kw),
            BinaryInputObject(objectIdentifier=("binary-input", 30 + b), objectName=f"BAY{b}'Avail", presentValue="active", statusFlags=FLAGS),
        ]
    return Application.from_object_list(objects)


class AHU:
    """The air handling unit's model."""

    def __init__(self, app):
        self.app = app
        self.faults = {}
        self.frozen = None
        self.front = 0.0
        self.rng = random.Random(11)

    def obj(self, typ, inst):
        return self.app.get_object_id(ObjectIdentifier((typ, inst)))

    def set(self, typ, inst, value):
        self.obj(typ, inst).presentValue = value

    def step(self, dt):
        n = self.rng.gauss
        t = time.time()
        if self.faults.get("flatline"):
            self.front += 0.3 * dt
        else:
            self.front = max(0.0, self.front - 2.0 * dt)
        ta = 6 + 1.5 * math.sin(t / 600) - self.front + n(0, 0.03)
        tr = 21 + n(0, 0.05)
        damper = 30.0
        tm = tr + damper / 100 * (ta - tr)
        sp = float(self.obj("analog-value", 1).presentValue)
        hv = min(100.0, max(0.0, (sp - tm) / 0.15 + n(0, 0.5)))
        cv = 0.0
        if self.faults.get("simheat"):
            cv = 40.0
            hv = min(100.0, hv + 40 * 0.12 / 0.15)
        occ = not self.faults.get("fannight")
        fan = True
        ts = sp + n(0, 0.15)
        if self.faults.get("flatline"):
            if self.frozen is None:
                self.frozen = round(ts, 2)
            ts = self.frozen
        else:
            self.frozen = None
        dp = 320.0 + n(0, 3) if self.faults.get("filter") else 120.0 + n(0, 3)
        fb = 0.0 if self.faults.get("damper") else damper + n(0, 0.3)
        self.set("analog-input", 1, ts)
        self.set("analog-input", 2, ta)
        self.set("analog-input", 3, tr)
        self.set("analog-input", 4, tm + n(0, 0.05))
        self.set("analog-input", 5, dp)
        self.set("analog-input", 6, fb)
        self.set("analog-value", 2, hv)
        self.set("analog-value", 3, cv)
        self.set("analog-value", 4, damper)
        self.set("binary-input", 1, "active" if fan else "inactive")
        self.set("binary-value", 1, "active" if occ else "inactive")


async def run_model(ahu):
    while True:
        ahu.step(0.5)
        await asyncio.sleep(0.5)


def slots(obj):
    out = {}
    for i, pv in enumerate(obj.priorityArray):
        choice = getattr(pv, "_choice", None)
        if choice and choice != "null":
            out[str(i + 1)] = str(getattr(pv, choice))
    return out


async def control(app, ahu, port):
    async def handle(reader, writer):
        line = (await reader.readline()).decode()
        while (await reader.readline()) not in (b"\r\n", b"\n", b""):
            pass
        status, body = "404 Not Found", "not found\n"
        try:
            _, target, _ = line.split(" ", 2)
            url = urlparse(target)
            q = {k: v[0] for k, v in parse_qs(url.query).items()}
            if url.path == "/state":
                bays = {}
                for b in (1, 2):
                    bv = ahu.obj("binary-value", 10 + b)
                    bays[f"BAY{b}"] = {"present_value": str(bv.presentValue), "priority": slots(bv)}
                body = json.dumps({"bays": bays, "faults": [k for k, v in ahu.faults.items() if v]}) + "\n"
                status = "200 OK"
            elif url.path == "/fault":
                ahu.faults[q["name"]] = q.get("on", "1") == "1"
                status, body = "200 OK", "ok\n"
            elif url.path == "/set":
                obj = ahu.obj(q["type"], int(q["instance"]))
                value = q["value"]
                if q["type"].startswith("binary"):
                    obj.presentValue = value
                elif q["type"].startswith("multi-state"):
                    obj.presentValue = int(value)
                else:
                    obj.presentValue = float(value)
                status, body = "200 OK", "ok\n"
        except Exception as exc:  # report, keep serving
            status, body = "400 Bad Request", f"{exc}\n"
        writer.write(f"HTTP/1.0 {status}\r\nContent-Length: {len(body)}\r\n\r\n{body}".encode())
        await writer.drain()
        writer.close()

    server = await asyncio.start_server(handle, "127.0.0.1", port)
    async with server:
        await server.serve_forever()


async def main():
    p = argparse.ArgumentParser()
    p.add_argument("--address", default="127.0.0.1:47811")
    p.add_argument("--instance", type=int, default=3001)
    p.add_argument("--control", type=int, default=18085)
    args = p.parse_args()
    app = build(args.instance, args.address)
    ahu = AHU(app)
    print(f"bldsim: device {args.instance} at {args.address}", flush=True)
    asyncio.get_running_loop().create_task(run_model(ahu))
    await control(app, ahu, args.control)


if __name__ == "__main__":
    asyncio.run(main())
