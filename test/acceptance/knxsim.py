"""A KNX IP interface with a few room devices behind it, for the acceptance run.

Frames are parsed and built with xknx, an independent KNX implementation:
the driver is checked against it, not against code of ours. It serves
KNXnet/IP tunnelling (connect, connection state, disconnect, tunnelling
requests with acknowledgements and L_Data confirmations) and plays the bus:

    1/1/1  9.001  room temperature (sends its value when changed)
    1/1/2  9.001  room setpoint     (written by the supervisor)
    1/2/1  1.001  light status      (follows a write on 1/2/0)
    1/2/0  1.001  light switch
    1/3/1  5.001  blind position %
    1/4/1  14.056 power, W

    python knxsim.py --address 127.0.0.1:3671 --control 18096

--points and --follows give it other devices, as JSON: {"1/1/1": ["9.001", 21.5]}
and {"1/2/0": "1/2/1"}.

The control port takes GET /set?ga=1/1/1&value=22.5 (the device sends a
GroupValueWrite, as a sensor does on change; the value is JSON), GET
/send?ga=1/1/1&hex=7fff (it sends these bytes; bits=1 for a value of up to six
bits), GET /mute?ga=1/1/1 (from now on it answers no read), GET /close (the
interface closes the tunnel) and GET /state (the values the bus holds, the
writes received, how many reads of every address, how many tunnels were
opened).
"""

import argparse
import asyncio
import json
from urllib.parse import parse_qs, urlparse

from xknx.cemi import CEMIFrame, CEMILData, CEMIMessageCode
from xknx.cemi.flags import CEMIFlags
from xknx.dpt import DPTArray, DPTBase, DPTBinary
from xknx.knxip import (
    HPAI, ConnectionStateResponse, ConnectResponse, DisconnectRequest, DisconnectResponse, KNXIPFrame,
    TunnellingAck, TunnellingRequest,
)
from xknx.knxip.connect_response import ConnectResponseData
from xknx.knxip.knxip_enum import KNXIPServiceType
from xknx.telegram import GroupAddress, IndividualAddress
from xknx.telegram.apci import GroupValueRead, GroupValueResponse, GroupValueWrite
from xknx.telegram.tpci import TDataGroup

POINTS = {
    "1/1/1": ("9.001", 21.5),
    "1/1/2": ("9.001", 21.0),
    "1/2/1": ("1.001", False),
    "1/2/0": ("1.001", False),
    "1/3/1": ("5.001", 40),
    "1/4/1": ("14.056", 1234.5),
}
FOLLOWS = {"1/2/0": "1/2/1"}  # a switch and its status
DEVICE = IndividualAddress("1.1.10")
TUNNEL = IndividualAddress("1.1.250")


class Bus:
    def __init__(self, address):
        self.address = address
        self.values = {ga: v for ga, (_, v) in POINTS.items()}
        self.writes = []
        self.reads = {}
        self.mute = set()
        self.tunnels = 0
        self.transport = None
        self.client = None  # address of the tunnel's client
        self.channel = 1
        self.send_seq = 0
        self.connected = False

    def payload(self, ga):
        dpt, _ = POINTS[ga]
        return DPTBase.parse_transcoder(dpt).to_knx(self.values[ga])

    def value_of(self, ga, payload):
        dpt, _ = POINTS[ga]
        v = DPTBase.parse_transcoder(dpt).from_knx(payload)
        return v.as_dict() if hasattr(v, "as_dict") else getattr(v, "value", v)

    def indicate(self, ga, apci_cls):
        """A device on the bus sends the value of an address."""
        self.telegram(ga, apci_cls(self.payload(ga)))

    def telegram(self, ga, payload):
        if not self.connected or self.client is None:
            return
        cemi = CEMIFrame(code=CEMIMessageCode.L_DATA_IND, data=CEMILData(
            src_addr=DEVICE, dst_addr=GroupAddress(ga), tpci=TDataGroup(), payload=payload))
        self.send(TunnellingRequest(communication_channel_id=self.channel,
                                    sequence_counter=self.send_seq, raw_cemi=cemi.to_knx()))
        self.send_seq = (self.send_seq + 1) % 256

    def send(self, body):
        self.transport.sendto(KNXIPFrame.init_from_body(body).to_knx(), self.client)


class Protocol(asyncio.DatagramProtocol):
    def __init__(self, bus):
        self.bus = bus

    def connection_made(self, transport):
        self.bus.transport = transport

    def datagram_received(self, data, addr):
        bus = self.bus
        try:
            frame, _ = KNXIPFrame.from_knx(data)
        except Exception:  # not ours
            return
        st = frame.header.service_type_ident
        body = frame.body
        if st == KNXIPServiceType.CONNECT_REQUEST:
            ep = body.data_endpoint
            bus.client = addr if ep.ip_addr == "0.0.0.0" else (ep.ip_addr, ep.port)
            bus.connected, bus.send_seq = True, 0
            bus.tunnels += 1
            bus.send(ConnectResponse(communication_channel=bus.channel, data_endpoint=HPAI(*bus.address),
                                     crd=ConnectResponseData(individual_address=TUNNEL)))
        elif st == KNXIPServiceType.CONNECTIONSTATE_REQUEST:
            bus.send(ConnectionStateResponse(communication_channel_id=bus.channel))
        elif st == KNXIPServiceType.DISCONNECT_REQUEST:
            bus.send(DisconnectResponse(communication_channel_id=bus.channel))
            bus.connected = False
        elif st == KNXIPServiceType.TUNNELLING_REQUEST:
            bus.send(TunnellingAck(communication_channel_id=bus.channel, sequence_counter=body.sequence_counter))
            cemi = CEMIFrame.from_knx(body.raw_cemi)
            asyncio.get_running_loop().call_later(0.01, self.on_request, cemi)

    def on_request(self, cemi):
        bus = self.bus
        ldata = cemi.data
        ga = str(ldata.dst_addr)
        # The bus took it: L_Data.con, the request echoed.
        con = CEMIFrame(code=CEMIMessageCode.L_DATA_CON, data=CEMILData(
            flags=CEMIFlags(), src_addr=TUNNEL, dst_addr=ldata.dst_addr, tpci=ldata.tpci, payload=ldata.payload))
        bus.send(TunnellingRequest(communication_channel_id=bus.channel, sequence_counter=bus.send_seq,
                                   raw_cemi=con.to_knx()))
        bus.send_seq = (bus.send_seq + 1) % 256
        if ga not in POINTS:
            return
        if isinstance(ldata.payload, GroupValueRead):
            bus.reads[ga] = bus.reads.get(ga, 0) + 1
            if ga not in bus.mute:
                bus.indicate(ga, GroupValueResponse)
        elif isinstance(ldata.payload, GroupValueWrite):
            value = bus.value_of(ga, ldata.payload.value)
            bus.values[ga] = value
            bus.writes.append({"ga": ga, "value": value})
            if ga in FOLLOWS:  # the actuator switches and reports its status
                bus.values[FOLLOWS[ga]] = value
                bus.indicate(FOLLOWS[ga], GroupValueWrite)


async def control(bus, port):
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
                status, body = "200 OK", json.dumps({"values": bus.values, "writes": bus.writes, "reads": bus.reads,
                                                     "tunnels": bus.tunnels, "connected": bus.connected}) + "\n"
            elif url.path == "/set":
                bus.values[q["ga"]] = json.loads(q["value"])
                bus.indicate(q["ga"], GroupValueWrite)
                status, body = "200 OK", "ok\n"
            elif url.path == "/send":
                raw = DPTBinary(int(q["bits"])) if "bits" in q else DPTArray(tuple(bytes.fromhex(q["hex"])))
                bus.telegram(q["ga"], GroupValueWrite(raw))
                status, body = "200 OK", "ok\n"
            elif url.path == "/mute":
                bus.mute.add(q["ga"])
                status, body = "200 OK", "ok\n"
            elif url.path == "/close":
                bus.send(DisconnectRequest(communication_channel_id=bus.channel, control_endpoint=HPAI(*bus.address)))
                bus.connected = False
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
    global POINTS, FOLLOWS
    p = argparse.ArgumentParser()
    p.add_argument("--address", default="127.0.0.1:3671")
    p.add_argument("--control", type=int, default=0)
    p.add_argument("--points", type=json.loads, default=POINTS)
    p.add_argument("--follows", type=json.loads, default=FOLLOWS)
    args = p.parse_args()
    POINTS, FOLLOWS = args.points, args.follows
    host, port = args.address.rsplit(":", 1)
    bus = Bus((host, int(port)))
    loop = asyncio.get_running_loop()
    await loop.create_datagram_endpoint(lambda: Protocol(bus), local_addr=(host, int(port)))
    print(f"knxsim: KNX IP interface at {args.address}", flush=True)
    if args.control:
        await control(bus, args.control)
    else:
        await asyncio.Future()


if __name__ == "__main__":
    asyncio.run(main())
