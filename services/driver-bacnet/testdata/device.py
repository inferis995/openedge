"""A BACnet/IP device with a point of every type, built on BACpypes3.

It is as limited as a small field controller when told so: --max-apdu bounds
its messages, which it never sends in segments, and --no-rpm leaves out
ReadPropertyMultiple. The tests change what it holds with WriteProperty.
"""

import argparse
import asyncio

from bacpypes3.apdu import RejectPDU
from bacpypes3.app import Application
from bacpypes3.basetypes import EngineeringUnits, Segmentation, StatusFlags
from bacpypes3.local.analog import AnalogInputObject, AnalogOutputObject, AnalogValueObject, AnalogValueObjectCmd
from bacpypes3.local.binary import BinaryInputObject, BinaryOutputObject, BinaryValueObjectCmd
from bacpypes3.local.cmd import Commandable
from bacpypes3.local.device import DeviceObject
from bacpypes3.local.multistate import MultiStateInputObject, MultiStateOutputObject
from bacpypes3.local.networkport import NetworkPortObject
from bacpypes3.local.object import Object
from bacpypes3.object import (
    AccumulatorObject, CharacterStringValueObject, IntegerValueObject, LargeAnalogValueObject, MultiStateValueObject,
    PositiveIntegerValueObject,
)


class Flagged:
    """An object whose status flags are the ones it was given, not worked out."""

    @property
    def statusFlags(self):
        return self.__dict__.get("_flags", StatusFlags([0, 0, 0, 0]))

    @statusFlags.setter
    def statusFlags(self, value):
        if value is not None:
            self.__dict__["_flags"] = value


class AnalogInput(Flagged, AnalogInputObject):
    pass


class AnalogValueCmd(Flagged, AnalogValueObjectCmd):
    pass


class IntegerValue(Commandable, Object, IntegerValueObject):
    pass


class PositiveIntegerValue(Commandable, Object, PositiveIntegerValueObject):
    pass


class LargeAnalogValue(Commandable, Object, LargeAnalogValueObject):
    pass


class CharacterStringValue(Commandable, Object, CharacterStringValueObject):
    pass


class MultiStateValue(Commandable, Object, MultiStateValueObject):
    pass


class Accumulator(Object, AccumulatorObject):
    pass


class Device(Application):
    rpm = True

    async def do_ReadPropertyMultipleRequest(self, apdu):
        if self.rpm:
            await super().do_ReadPropertyMultipleRequest(apdu)
        else:
            await self.response(RejectPDU(reason=9, context=apdu))


def build(args):
    limits = {}
    if args.max_apdu:
        limits = dict(maxApduLengthAccepted=args.max_apdu, segmentationSupported=Segmentation.noSegmentation)
    flags = StatusFlags([0, 0, 0, 0])

    def point(cls, kind, instance, value, **more):
        return cls(objectIdentifier=(kind, instance), objectName=f"{kind} {instance}", presentValue=value, statusFlags=flags, **more)

    states = dict(numberOfStates=3, stateText=["Off", "Comfort", "Economy"])
    objects = [
        DeviceObject(objectIdentifier=("device", args.instance), objectName=f"Device {args.instance}", vendorIdentifier=999,
                     vendorName="OpenEdge", modelName="Test device", firmwareRevision="1.2", serialNumber="SN-7", **limits),
        NetworkPortObject(args.address, objectIdentifier=("network-port", 1), objectName="Port"),
        point(AnalogInput, "analog-input", 1, 21.3, units=EngineeringUnits.degreesCelsius, covIncrement=0.1,
              reliability="noFaultDetected", outOfService=False),
        point(AnalogOutputObject, "analog-output", 1, 40.0, relinquishDefault=40.0, covIncrement=0.1),
        point(AnalogValueCmd, "analog-value", 1, 19.0, relinquishDefault=19.0, covIncrement=0.1),
        point(BinaryInputObject, "binary-input", 1, "active", inactiveText="Stopped", activeText="Running"),
        point(BinaryOutputObject, "binary-output", 1, "inactive", relinquishDefault="inactive"),
        point(BinaryValueObjectCmd, "binary-value", 1, "inactive", relinquishDefault="inactive"),
        point(MultiStateInputObject, "multi-state-input", 1, 3, **states),
        point(MultiStateOutputObject, "multi-state-output", 1, 1, relinquishDefault=1, **states),
        point(MultiStateValue, "multi-state-value", 1, 2, relinquishDefault=2, **states),
        point(IntegerValue, "integer-value", 1, -70000, relinquishDefault=-70000),
        point(PositiveIntegerValue, "positive-integer-value", 1, 3000000000, relinquishDefault=3000000000),
        point(LargeAnalogValue, "large-analog-value", 1, 123456789.125, relinquishDefault=123456789.125),
        point(CharacterStringValue, "characterstring-value", 1, "Pronto", relinquishDefault="Pronto"),
        point(Accumulator, "accumulator", 1, 4000000000),
    ]
    for i in range(args.extra):
        objects.append(point(AnalogValueObject, "analog-value", 100 + i, float(i), covIncrement=0.1))
    app = Device.from_object_list(objects)
    app.rpm = not args.no_rpm
    return app


async def main():
    p = argparse.ArgumentParser()
    p.add_argument("--address", required=True)
    p.add_argument("--instance", type=int, required=True)
    p.add_argument("--max-apdu", type=int, default=0)
    p.add_argument("--no-rpm", action="store_true")
    p.add_argument("--extra", type=int, default=0)
    app = build(p.parse_args())
    await asyncio.Future()
    del app


if __name__ == "__main__":
    asyncio.run(main())
