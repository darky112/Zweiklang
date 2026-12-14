import asyncio
import struct
import unittest

from gpu_socket import service
from test_worker import FakeModels
from worker import HOP


class SocketTests(unittest.TestCase):
    def run_frames(self, messages, query=b""):
        events = iter([{"type": "websocket.connect"}] +
                      [{"type": "websocket.receive", "bytes": m} for m in messages] +
                      [{"type": "websocket.disconnect"}])
        replies = []

        async def receive():
            return next(events)

        async def send(message):
            replies.append(message)
        models = FakeModels()
        if messages[0] == b"TEST":
            models.embed = lambda wave: None
        asyncio.run(service(models, "NVIDIA H100 80GB HBM3")(
            {"type": "websocket", "path": "/separate", "query_string": query}, receive, send))
        return replies

    def test_sizes_and_handshake(self):
        for rate in [16000, 44100, 48000, 96000]:
            replies = self.run_frames([b"ZK05" + struct.pack("<I", rate), bytes(2 * rate * 40 // 50)])
            self.assertEqual(replies[1]["bytes"], b"ZK05")
            self.assertEqual(len(replies[2]["bytes"]), HOP * 8)

    def test_device_opt_in(self):
        self.assertEqual(self.run_frames([b"TEST"], b"device=1")[1]["bytes"], b"ZK05NVIDIA H100 80GB HBM3")
        self.assertEqual(self.run_frames([b"TEST"])[1]["bytes"], b"ZK05")

    def test_reject(self):
        for frames in [[b"wrong"], [b"ZK05" + struct.pack("<I", 3)],
                       [b"ZK05" + struct.pack("<I", 48000), bytes(8)]]:
            self.assertEqual(self.run_frames(frames)[-1]["code"], 1011)

    def test_probe(self):
        replies = self.run_frames([b"TEST"] + [bytes(40 * 1920)] * 10)
        self.assertEqual(replies[-1]["code"], 1000)
        self.assertEqual(len(replies), 13)
        self.assertEqual(replies[2]["bytes"], bytes(HOP * 8))
