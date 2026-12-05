"""A BACnet/IP device for the acceptance run, built on BACpypes3.

An independent implementation of the protocol: the driver is checked against
it, not against code of ours. It behaves as an air handling unit controller
on a building network: analog, binary and multi-state points with names,
descriptions and units, change-of-value subscriptions, segmented answers.

    python bacnetsim.py --address 127.0.0.1:47808 --instance 1001 \
        --control 18098 [--extra 400]

--extra adds that many analog values, so the object list no longer fits in
one 1476-byte message: the client has to take a segmented answer.

The control port takes  GET /set?type=analog-input&instance=1&value=21.5
to change a present value, as the field would.
"""

import argparse
import asyncio
from urllib.parse import parse_qs, urlparse

from bacpypes3.app import Application
from bacpypes3.local.analog import AnalogInputObject, AnalogValueObject
from bacpypes3.local.binary import BinaryInputObject
from bacpypes3.local.multistate import MultiStateValueObject
from bacpypes3.local.device import DeviceObject
from bacpypes3.local.networkport import NetworkPortObject
from bacpypes3.basetypes import EngineeringUnits, StatusFlags
from bacpypes3.primitivedata import ObjectIdentifier


def build(instance, name, address, extra):
    device = DeviceObject(
        objectIdentifier=("device", instance),
        objectName=name,
        vendorIdentifier=999,
        vendorName="OpenEdge acceptance",
        modelName="AHU simulator",
    )
    port = NetworkPortObject(address, objectIdentifier=("network-port", 1), objectName="NetworkPort-1")
    flags = StatusFlags([0, 0, 0, 0])
    objects = [
        AnalogInputObject(
            objectIdentifier=("analog-input", 1),
            objectName="AHU01'TSu",
            description="Supply air temperature",
            presentValue=18.5,
            units=EngineeringUnits.degreesCelsius,
            statusFlags=flags,
            covIncrement=0.1,
        ),
        AnalogInputObject(
            objectIdentifier=("analog-input", 2),
            objectName="AHU01'HuSu",
            description="Supply air humidity",
            presentValue=45.0,
            units=EngineeringUnits.percentRelativeHumidity,
            statusFlags=flags,
            covIncrement=1.0,
        ),
        AnalogValueObject(
            objectIdentifier=("analog-value", 1),
            objectName="AHU01'TSuSp",
            description="Supply air setpoint",
            presentValue=19.0,
            units=EngineeringUnits.degreesCelsius,
            statusFlags=flags,
        ),
        BinaryInputObject(
            objectIdentifier=("binary-input", 1),
            objectName="AHU01'FanSu'Fb",
            description="Supply fan running",
            presentValue="active",
            statusFlags=flags,
        ),
        MultiStateValueObject(
            objectIdentifier=("multi-state-value", 1),
            objectName="AHU01'OpMod",
            description="Operating mode",
            presentValue=2,
            numberOfStates=3,
            stateText=["Off", "Comfort", "Economy"],
            statusFlags=flags,
        ),
    ]
    for i in range(extra):
        objects.append(
            AnalogValueObject(
                objectIdentifier=("analog-value", 100 + i),
                objectName=f"AHU01'Spare{i:03d}",
                presentValue=float(i),
                units=EngineeringUnits.noUnits,
                statusFlags=flags,
            )
        )
    app = Application.from_object_list([device, port] + objects)
    return app


async def control(app, port):
    async def handle(reader, writer):
        line = (await reader.readline()).decode()
        while (await reader.readline()) not in (b"\r\n", b"\n", b""):
            pass
        status, body = "404 Not Found", "not found\n"
        try:
            _, target, _ = line.split(" ", 2)
            url = urlparse(target)
            if url.path == "/set":
                q = {k: v[0] for k, v in parse_qs(url.query).items()}
                obj = app.get_object_id(ObjectIdentifier((q["type"], int(q["instance"]))))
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
    p.add_argument("--address", default="127.0.0.1:47808")
    p.add_argument("--instance", type=int, default=1001)
    p.add_argument("--name", default="AHU-01")
    p.add_argument("--control", type=int, default=0)
    p.add_argument("--extra", type=int, default=0)
    args = p.parse_args()
    app = build(args.instance, args.name, args.address, args.extra)
    print(f"bacnetsim: device {args.instance} at {args.address}", flush=True)
    if args.control:
        await control(app, args.control)
    else:
        await asyncio.Future()


if __name__ == "__main__":
    asyncio.run(main())
