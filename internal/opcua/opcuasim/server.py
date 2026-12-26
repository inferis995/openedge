"""An OPC UA server for the tests, made with asyncua: nobody who wrote the
driver wrote it. It takes commands on its standard input, one JSON list a line
(["set", "Speed", 3]), and answers each with a line.
"""

import argparse
import asyncio
import dataclasses
import datetime
import json
import logging
import sys
import uuid

from asyncua import Server, ua
from asyncua.common import connection, utils
from asyncua.server.internal_subscription import InternalSubscription
from asyncua.server.monitored_item_service import MonitoredItemService
from asyncua.server.user_managers import User, UserRole

URI = "http://openedge.test/plc"
T = ua.VariantType


class Users:
    """One user with a password, and everybody else without one, if allowed."""

    def __init__(self, anonymous):
        self.anonymous = anonymous

    def get_user(self, iserver, username=None, password=None, certificate=None):
        if username is None and not self.anonymous:
            return None
        if username is not None and (username, password) != ("operator", " secret "):
            return None
        return User(role=UserRole.User)


class Sim:
    def __init__(self, args):
        self.args = args
        self.refused = set()  # nodes that cannot be monitored
        self.mute = False  # subscriptions say nothing, not even that they are alive
        self.max_read = 0
        self.reads = 0
        self.kept = {}  # the values of the nodes with a status

    async def start(self):
        a = self.args
        s = self.server = Server(user_manager=Users(not a.no_anonymous))
        await s.init()
        s.set_endpoint(f"opc.tcp://127.0.0.1:{a.port}")
        s.set_server_name("Test PLC")
        await s.set_build_info("urn:test", "Test & Sons", "Test PLC", "1.2.3", "77", datetime.datetime(2026, 1, 2))
        P = ua.SecurityPolicyType
        s.set_security_policy([P.NoSecurity])
        if a.cert:
            await s.load_certificate(a.cert)
            await s.load_private_key(a.key)
            s.set_security_policy([P.NoSecurity, P.Basic256Sha256_Sign, P.Basic256Sha256_SignAndEncrypt,
                                   P.Aes128Sha256RsaOaep_SignAndEncrypt, P.Aes256Sha256RsaPss_SignAndEncrypt])
        if a.first_namespace:
            await s.register_namespace("http://openedge.test/other")
        self.ns = await s.register_namespace(URI)
        self.patch()
        await self.nodes()
        await s.start()

    def patch(self):
        sim = self
        attributes = self.server.iserver.attribute_service
        read, publish, create = attributes.read, InternalSubscription.publish_results, MonitoredItemService._create_data_change_monitored_item

        def limited_read(params, **kw):
            if len(params.NodesToRead) > 1:  # not the ones that ask whether the server is there
                sim.reads += 1
            if sim.max_read and len(params.NodesToRead) > sim.max_read:
                raise utils.ServiceError(ua.StatusCodes.BadTooManyOperations)
            return read(params, **kw)

        async def muted(sub, requestdata=None):
            return False if sim.mute else await publish(sub, requestdata)

        async def picky(service, params, denial):
            if params.ItemToMonitor.NodeId.Identifier in sim.refused:
                return ua.MonitoredItemCreateResult(StatusCode=ua.StatusCode(ua.StatusCodes.BadMonitoringModeInvalid))
            return await create(service, params, denial)

        attributes.read = limited_read
        InternalSubscription.publish_results = muted
        MonitoredItemService._create_data_change_monitored_item = picky
        if self.args.lifetime:
            opened = connection.SecureConnection.open

            def short(conn, params, server, *rest):
                params.RequestedLifetime = sim.args.lifetime
                return opened(conn, params, server, *rest)

            connection.SecureConnection.open = short

    def id(self, name):
        return ua.NodeId(name, self.ns)

    async def variable(self, parent, name, value, kind=None, writable=True, **kw):
        v = await parent.add_variable_with_id(self.id(name), ua.QualifiedName(name, self.ns), ua.Variant(value, kind), **kw)
        if writable:
            await v.set_writable()
        return v

    async def folder(self, name):
        return await self.server.nodes.objects.add_folder_with_id(self.id(name), ua.QualifiedName(name, self.ns))

    async def nodes(self):
        plc = await self.folder("PLC")
        for name, value, kind in [
            ("Bool", True, T.Boolean), ("SByte", -5, T.SByte), ("Byte", 200, T.Byte), ("Int16", -1234, T.Int16),
            ("UInt16", 65000, T.UInt16), ("Int32", -100000, T.Int32), ("UInt32", 4000000000, T.UInt32),
            ("Int64", -9007199254740993, T.Int64), ("UInt64", 18446744073709551615, T.UInt64), ("Float", 21.5, T.Float),
            ("Double", 0.1, T.Double), ("String", "ciao", T.String), ("LocalizedText", ua.LocalizedText("Marcia"), T.LocalizedText),
            ("DateTime", datetime.datetime(2026, 1, 2, 3, 4, 5, tzinfo=datetime.timezone.utc), T.DateTime),
            ("Guid", uuid.UUID("09087e75-8e5e-499b-954f-f2a9603db28a"), T.Guid), ("ByteString", b"\x01\xab", T.ByteString),
            ("Array", [10, 20, 30], T.Int16), ("Bytes", [1, 2, 3], T.Byte), ("Matrix", [[1, 2], [3, 4]], T.Int32),
            ("Range", ua.Range(0, 100), T.ExtensionObject), ("Speed", 0, T.Int32), ("Level", 1.5, T.Double),
            ('"DB1"."Levels"', [1.0, 2.0, 3.0], T.Float), ('"DB1"."Levels"[1]', 22.0, T.Float), ("Huge", [0] * 70000, T.Byte),
        ]:
            await self.variable(plc, name, value, kind)
        await self.variable(plc, "Enum", 0, T.Int32, datatype=ua.NodeId(ua.ObjectIds.ServerState))
        await self.variable(plc, "ReadOnly", 5, T.Int32, writable=False)
        secret = await self.variable(plc, "NotReadable", 5, T.Int32, writable=False)
        for a in ua.AttributeIds.AccessLevel, ua.AttributeIds.UserAccessLevel:
            await secret.write_attribute(a, ua.DataValue(ua.Variant(0, T.Byte)))
        clamped = await self.variable(plc, "Clamped", 0, T.Int32)

        def clamp(node, attribute, value):
            if value.Value.Value > 100:
                value = dataclasses.replace(value, Value=ua.Variant(100, T.Int32))
            node.attributes[attribute].value = value

        self.server.set_attribute_value_setter(clamped.nodeid, clamp)
        many = await self.folder("Many")
        for i in range(2500):
            await self.variable(many, f"N{i}", i, T.Int32, writable=False)
        # References in a circle: from a folder to the other and back, and from
        # one to itself. Other servers have them; asyncua refuses to make them.
        await many.add_reference(plc.nodeid, ua.NodeIds.Organizes)
        space = self.server.iserver.aspace
        up = space[many.nodeid].references[-1]
        for name in "PLC", "Many":
            space[plc.nodeid].references.append(dataclasses.replace(up, NodeId=self.id(name), BrowseName=ua.QualifiedName(name, self.ns)))

    # The commands.

    async def set(self, name, value, seconds=None):
        node = self.server.get_node(self.id(name))
        kind = (await node.read_data_value(raise_on_bad_status=False)).Value.VariantType
        utc = datetime.timezone.utc
        at = datetime.datetime.fromtimestamp(seconds, utc) if seconds else datetime.datetime.now(utc)
        await self.server.write_attribute_value(node.nodeid, ua.DataValue(ua.Variant(value, kind), SourceTimestamp=at))

    async def status(self, name, code):
        node = self.server.get_node(self.id(name))
        if name not in self.kept:
            self.kept[name] = (await node.read_data_value()).Value
        await self.server.write_attribute_value(node.nodeid, ua.DataValue(self.kept[name], ua.StatusCode(getattr(ua.StatusCodes, code))))

    async def get(self, name):
        return await self.server.get_node(self.id(name)).read_value()

    async def add(self, name, value):
        await self.variable(self.server.get_node(self.id("PLC")), name, value, T.Int32)

    async def limit(self, name, n):
        """An operation limit, as the server declares it."""
        node = ua.NodeId(getattr(ua.ObjectIds, "Server_ServerCapabilities_OperationLimits_" + name))
        await self.server.write_attribute_value(node, ua.DataValue(ua.Variant(n, T.UInt32)))

    async def enforce(self, max_read):
        self.max_read = max_read

    async def refuse_subscriptions(self, on):
        self.server.iserver.max_subscriptions = 0 if on else 1000

    async def refuse_to_monitor(self, name):
        self.refused.add(name)

    async def silence(self, on):
        self.mute = on

    async def drop_subscriptions(self):
        """The server forgets them, and says so when it is asked."""
        service = self.server.iserver.subscription_service
        for sub in list(service.subscriptions.values()):
            await sub.stop()
        service.subscriptions.clear()

    async def end_subscriptions(self):
        """The server ends them with a notification."""
        for sub in list(self.server.iserver.subscription_service.subscriptions.values()):
            await sub.enqueue_statuschange(ua.StatusCode(ua.StatusCodes.BadTimeout))

    async def subscriptions(self):
        subs = self.server.iserver.subscription_service.subscriptions.values()
        return [[s.data.RevisedPublishingInterval, len(s.monitored_item_srv._monitored_items)] for s in subs]

    async def counters(self):
        return self.reads

    async def run(self):
        await self.start()
        print("ready", flush=True)
        lines = asyncio.StreamReader()
        await asyncio.get_running_loop().connect_read_pipe(lambda: asyncio.StreamReaderProtocol(lines), sys.stdin)
        while line := await lines.readline():
            what, *args = json.loads(line)
            try:
                answer = {"value": await getattr(self, what)(*args)}
            except Exception as e:  # the test shows it
                answer = {"error": repr(e)}
            print(json.dumps(answer, default=str), flush=True)


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--port", type=int)
    p.add_argument("--cert")
    p.add_argument("--key")
    p.add_argument("--no-anonymous", action="store_true")
    p.add_argument("--first-namespace", action="store_true", help="another namespace takes the number of the plant's")
    p.add_argument("--lifetime", type=int, help="how long a security token lasts, in ms")
    logging.disable()
    asyncio.run(Sim(p.parse_args()).run())
