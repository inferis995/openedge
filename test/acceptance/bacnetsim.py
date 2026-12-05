"""A BACnet/IP device for the acceptance run, built on BACpypes3.

An independent implementation of the protocol: the driver is checked against
it, not against code of ours. It behaves as an air handling unit controller
on a building network: analog, binary and multi-state points with names,
descriptions and units, change-of-value subscriptions, segmented answers,
commandable points with a priority array, a trend log of the supply air
temperature (read back with ReadRange), and an input with an intrinsic
high/low limit alarm that notifies --recipient (the driver's address)
through notification class 1, lists itself in GetEventInformation and can be
acknowledged (AcknowledgeAlarm). BACpypes3 sends the notifications; the two
alarm services and ReadRange, which it does not serve, are answered here
with its types.

    python bacnetsim.py --address 127.0.0.1:47808 --instance 1001 \
        --control 18098 [--extra 400]

--extra adds that many analog values, so the object list no longer fits in
one 1476-byte message: the client has to take a segmented answer.

The control port takes  GET /set?type=analog-input&instance=1&value=21.5
to change a present value, as the field would, and GET /state for what the
commandable points and the alarm hold.
"""

import argparse
import asyncio
import json
from urllib.parse import parse_qs, urlparse

import datetime

from bacpypes3.apdu import GetEventInformationACK, ReadRangeACK, SimpleAckPDU
from bacpypes3.app import Application
from bacpypes3.errors import ExecutionError
from bacpypes3.local.analog import AnalogInputObject, AnalogInputObjectIR, AnalogValueObject, AnalogValueObjectCmd
from bacpypes3.local.binary import BinaryInputObject, BinaryValueObjectCmd
from bacpypes3.object import CalendarObject, NotificationClassObject, TrendLogObject
from bacpypes3.constructeddata import ListOf
from bacpypes3.local.schedule import ScheduleObject
from bacpypes3.basetypes import (
    CalendarEntry, DailySchedule, DateRange, SpecialEvent, SpecialEventPeriod, TimeValue,
    DateTime, DaysOfWeek, Destination, DeviceAddress, EventState, EventTransitionBits,
    GetEventInformationEventSummary, LimitEnable, NotifyType, Recipient, TimeStamp,
    DeviceObjectPropertyReference, LogRecord, LogRecordLogDatum, ResultFlags,
)
from bacpypes3.primitivedata import Date, Real, Null, Time, Unsigned
from bacpypes3.local.multistate import MultiStateValueObject
from bacpypes3.local.device import DeviceObject
from bacpypes3.local.networkport import NetworkPortObject
from bacpypes3.basetypes import EngineeringUnits, StatusFlags
from bacpypes3.primitivedata import ObjectIdentifier


def bacnet_datetime(t):
    return DateTime(date=Date((t.year - 1900, t.month, t.day, t.isoweekday())),
                    time=Time((t.hour, t.minute, t.second, t.microsecond // 10000)))


def py_datetime(dt):
    y, mo, d, _ = dt.date
    h, mi, s, hu = dt.time
    return datetime.datetime(y + 1900, mo, d, h, mi, s, hu * 10000)


class SimApp(Application):
    """The two alarm services and ReadRange, which BACpypes3 does not serve."""

    acks = []
    # The trend log's buffer: (sequence number, local time, value), oldest
    # first, as the controller would keep it.
    trend = []
    trend_seq = 0
    trend_size = 2000

    def log_value(self, value, at=None):
        SimApp.trend_seq += 1
        SimApp.trend.append((SimApp.trend_seq, at or datetime.datetime.now(), value))
        del SimApp.trend[:-SimApp.trend_size]
        tl = self.get_object_id(ObjectIdentifier(("trend-log", 1)))
        tl.recordCount = len(SimApp.trend)
        tl.totalRecordCount = SimApp.trend_seq

    async def do_ReadRangeRequest(self, apdu):
        obj = self.get_object_id(apdu.objectIdentifier)
        if obj is None:
            raise ExecutionError(errorClass="object", errorCode="unknownObject")
        if not isinstance(obj, TrendLogObject) or str(apdu.propertyIdentifier) != "log-buffer":
            raise ExecutionError(errorClass="services", errorCode="propertyIsNotAList")
        buf, rng = SimApp.trend, apdu.range
        if rng is None:
            picked, more = list(buf), False
        else:
            if rng.byTime is not None:
                ref, count = py_datetime(rng.byTime.referenceTime), rng.byTime.count
                match = [r for r in buf if (r[1] > ref if count > 0 else r[1] < ref)]
            elif rng.bySequenceNumber is not None:
                ref, count = rng.bySequenceNumber.referenceSequenceNumber, rng.bySequenceNumber.count
                match = [r for r in buf if (r[0] >= ref if count > 0 else r[0] <= ref)]
            else:
                ref, count = rng.byPosition.referenceIndex, rng.byPosition.count
                match = buf[ref - 1:] if count > 0 else buf[:ref]
            picked = match[:count] if count > 0 else match[count:]
            more = len(match) > len(picked)
        records = [LogRecord(timestamp=bacnet_datetime(at), logDatum=LogRecordLogDatum(realValue=v),
                             statusFlags=StatusFlags([0, 0, 0, 0])) for _, at, v in picked]
        flags = ResultFlags([
            1 if picked and picked[0] is buf[0] else 0,
            1 if picked and picked[-1] is buf[-1] else 0,
            1 if more else 0,
        ])
        ack = ReadRangeACK(objectIdentifier=apdu.objectIdentifier, propertyIdentifier=apdu.propertyIdentifier,
                           resultFlags=flags, itemCount=len(records), itemData=ListOf(LogRecord)(records),
                           context=apdu)
        if picked:
            ack.firstSequenceNumber = picked[0][0]
        await self.response(ack)

    def event_objects(self):
        for obj in self.objectIdentifier.values():
            state = getattr(obj, "eventState", None)
            acked = getattr(obj, "ackedTransitions", None)
            if state is None or acked is None or getattr(obj, "eventEnable", None) is None:
                continue
            if state != EventState.normal or not all(acked):
                yield obj

    async def do_GetEventInformationRequest(self, apdu):
        summaries = []
        for obj in self.event_objects():
            nc = obj._notification_class_object
            summaries.append(GetEventInformationEventSummary(
                objectIdentifier=obj.objectIdentifier,
                eventState=obj.eventState,
                acknowledgedTransitions=obj.ackedTransitions,
                eventTimestamps=obj.eventTimeStamps,
                notifyType=obj.notifyType,
                eventEnable=obj.eventEnable,
                eventPriorities=nc.priority if nc else [0, 0, 0],
            ))
        await self.response(GetEventInformationACK(
            listOfEventSummaries=summaries, moreEvents=False, context=apdu))

    async def do_AcknowledgeAlarmRequest(self, apdu):
        obj = self.get_object_id(apdu.eventObjectIdentifier)
        if obj is None or getattr(obj, "ackedTransitions", None) is None:
            raise ExecutionError(errorClass="object", errorCode="unknownObject")
        state = apdu.eventStateAcknowledged
        index = 2 if state == EventState.normal else (1 if state == EventState.fault else 0)
        if apdu.timestamp != obj.eventTimeStamps[index]:
            # The acknowledgement names another occurrence of the event.
            raise ExecutionError(errorClass="services", errorCode="invalidTimeStamp")
        acked = list(obj.ackedTransitions)
        acked[index] = 1
        obj.ackedTransitions = EventTransitionBits(acked)
        self.acks.append({"object": str(apdu.eventObjectIdentifier), "state": str(state),
                          "source": str(apdu.acknowledgmentSource)})
        await self.response(SimpleAckPDU(context=apdu))


def build(instance, name, address, extra, recipient=None):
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
        # Commandable: a priority array, relinquish default 19.
        AnalogValueObjectCmd(
            objectIdentifier=("analog-value", 1),
            objectName="AHU01'TSuSp",
            description="Supply air setpoint",
            presentValue=19.0,
            relinquishDefault=19.0,
            units=EngineeringUnits.degreesCelsius,
            statusFlags=flags,
            covIncrement=0.1,
        ),
        BinaryValueObjectCmd(
            objectIdentifier=("binary-value", 1),
            objectName="AHU01'FanSu'Cmd",
            description="Supply fan command",
            presentValue="inactive",
            relinquishDefault="inactive",
            statusFlags=flags,
        ),
        # Return air temperature with a high limit of 30 °C: an alarm.
        AnalogInputObjectIR(
            objectIdentifier=("analog-input", 3),
            objectName="AHU01'TRa",
            description="Return air temperature",
            presentValue=22.0,
            units=EngineeringUnits.degreesCelsius,
            statusFlags=flags,
            covIncrement=0.1,
            eventState=EventState.normal,
            timeDelay=0,
            notificationClass=1,
            highLimit=30.0,
            lowLimit=5.0,
            deadband=1.0,
            limitEnable=LimitEnable([1, 1]),
            eventEnable=EventTransitionBits([1, 1, 1]),
            ackedTransitions=EventTransitionBits([1, 1, 1]),
            notifyType=NotifyType.alarm,
            eventTimeStamps=[TimeStamp(sequenceNumber=0)] * 3,
            eventDetectionEnable=True,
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
    all_day = dict(fromTime=Time((0, 0, 0, 0)), toTime=Time((23, 59, 59, 99)))
    recipients = []
    if recipient:
        recipients.append(Destination(
            validDays=DaysOfWeek([1] * 7),
            recipient=Recipient(address=DeviceAddress(recipient)),
            processIdentifier=Unsigned(7),
            issueConfirmedNotifications=True,
            transitions=EventTransitionBits([1, 1, 1]),
            **all_day,
        ))
    # The unit's occupancy schedule: comfort 21 °C on working days 07:00-18:00,
    # 15 °C otherwise; Christmas and the holidays of calendar 1 are off.
    work = DailySchedule(daySchedule=[TimeValue(time=Time((7, 0, 0, 0)), value=Real(21.0)),
                                      TimeValue(time=Time((18, 0, 0, 0)), value=Null(()))])
    off = DailySchedule(daySchedule=[])
    objects.append(CalendarObject(
        objectIdentifier=("calendar", 1),
        objectName="Festivita",
        presentValue=False,
        dateList=[CalendarEntry(date=Date((126, 12, 25, 255))),
                  CalendarEntry(dateRange=DateRange(startDate=Date((126, 8, 10, 255)), endDate=Date((126, 8, 20, 255))))],
    ))
    objects.append(ScheduleObject(
        objectIdentifier=("schedule", 1),
        objectName="AHU01'Sched",
        presentValue=Real(15.0),
        scheduleDefault=Real(15.0),
        weeklySchedule=[work, work, work, work, work, off, off],
        exceptionSchedule=[
            SpecialEvent(period=SpecialEventPeriod(calendarReference=ObjectIdentifier(("calendar", 1))),
                         listOfTimeValues=[], eventPriority=10),
        ],
        listOfObjectPropertyReferences=[],
        priorityForWriting=16,
        effectivePeriod=DateRange(startDate=Date((255, 255, 255, 255)), endDate=Date((255, 255, 255, 255))),
        statusFlags=flags,
        reliability="noFaultDetected",
        outOfService=False,
    ))
    objects.append(NotificationClassObject(
        objectIdentifier=("notification-class", 1),
        objectName="NC-HVAC",
        notificationClass=1,
        # Supervisory alarms (64–95), events lower.
        priority=[80, 90, 200],
        ackRequired=EventTransitionBits([1, 1, 0]),
        recipientList=recipients,
    ))
    # The supply air temperature, logged every second (log-interval is in
    # hundredths), as a Desigo PX logs its points every few minutes.
    objects.append(TrendLogObject(
        objectIdentifier=("trend-log", 1),
        objectName="AHU01'TSu'TL",
        enable=True,
        stopWhenFull=False,
        bufferSize=SimApp.trend_size,
        logBuffer=[],
        recordCount=0,
        totalRecordCount=0,
        eventState=EventState.normal,
        loggingType="polled",
        logInterval=100,
        logDeviceObjectProperty=DeviceObjectPropertyReference(
            objectIdentifier=ObjectIdentifier(("analog-input", 1)), propertyIdentifier="presentValue"),
        statusFlags=flags,
    ))
    app = SimApp.from_object_list([device, port] + objects)
    return app


async def trend_logger(app):
    ai = app.get_object_id(ObjectIdentifier(("analog-input", 1)))
    while True:
        app.log_value(float(ai.presentValue))
        await asyncio.sleep(1)


async def control(app, port):
    async def handle(reader, writer):
        line = (await reader.readline()).decode()
        while (await reader.readline()) not in (b"\r\n", b"\n", b""):
            pass
        status, body = "404 Not Found", "not found\n"
        try:
            _, target, _ = line.split(" ", 2)
            url = urlparse(target)
            if url.path == "/state":
                def slots(obj):
                    out = {}
                    for i, pv in enumerate(obj.priorityArray):
                        v = getattr(pv, pv._choice) if getattr(pv, "_choice", None) else None
                        if v is not None and pv._choice != "null":
                            out[str(i + 1)] = str(v)
                    return out
                av = app.get_object_id(ObjectIdentifier(("analog-value", 1)))
                bv = app.get_object_id(ObjectIdentifier(("binary-value", 1)))
                ai = app.get_object_id(ObjectIdentifier(("analog-input", 3)))
                body = json.dumps({
                    "av1": {"present_value": float(av.presentValue), "priority": slots(av)},
                    "bv1": {"present_value": str(bv.presentValue), "priority": slots(bv)},
                    "ai3": {"event_state": str(ai.eventState), "acked": list(ai.ackedTransitions)},
                    "acks": SimApp.acks,
                }) + "\n"
                status = "200 OK"
            elif url.path == "/set":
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
    p.add_argument("--recipient", default="", help="address alarms are notified to, e.g. 127.0.0.1:47809")
    args = p.parse_args()
    app = build(args.instance, args.name, args.address, args.extra, args.recipient)
    print(f"bacnetsim: device {args.instance} at {args.address}", flush=True)
    asyncio.get_running_loop().create_task(trend_logger(app))
    if args.control:
        await control(app, args.control)
    else:
        await asyncio.Future()


if __name__ == "__main__":
    asyncio.run(main())
