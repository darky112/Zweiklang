import socket
import struct
import threading
import unittest

import numpy as np
from worker import Conversation, WINDOW, START, END, HOP, RATE, handle, read_exact


class FakeModels:
    """Supply already separated synthetic signals. No real model accuracy test."""
    def __init__(self):
        self.offset = 0
        self.order = [0, 1, 2]
        self.active = 3

    def separate(self, wave):
        assert wave.shape == (WINDOW,)
        x = (np.arange(WINDOW) + self.offset) / RATE
        self.offset += HOP
        signals = np.stack([np.sin(2 * np.pi * freq * x) * 0.3
                            for freq in [300, 450, 640]], axis=1)
        activity = np.zeros((624, 3))
        activity[:, :self.active] = 1
        return activity[:, self.order], signals[:, self.order]

    def embed(self, wave):
        freq = round(np.argmax(np.abs(np.fft.rfft(wave))) * RATE / len(wave))
        return np.eye(3)[[300, 450, 640].index(freq)]


class WorkerTests(unittest.TestCase):
    def test_permutation_and_return(self):
        models = FakeModels()
        session = Conversation(models)
        for order, active in [([0, 1, 2], 3), ([2, 0, 1], 3), ([0, 1, 2], 0),
                              ([1, 2, 0], 2), ([2, 1, 0], 3)]:
            models.order, models.active = order, active
            output = session.process(np.zeros(HOP, np.float32))
            block = np.frombuffer(output, dtype="<i2").reshape(HOP, 4)
            for track, freq in enumerate([300, 450, 640, None]):
                if track >= active:
                    self.assertFalse(block[:, track].any())
                else:
                    peak = np.argmax(abs(np.fft.rfft(block[:, track])))
                    self.assertEqual(round(peak * RATE / HOP), freq)
        self.assertFalse(Conversation(models).used)

    def test_context_and_lookahead(self):
        class Echo:
            def separate(self, wave):
                return np.tile([1, 0, 0], (624, 1)), np.tile(wave[:, None], (1, 3))

            def embed(self, wave):
                return np.array([1.0, 0.0])

        session = Conversation(Echo())
        inp = np.zeros(HOP, np.float32)
        inp[0], inp[-1] = 0.25, 0.75
        raw = session.process(inp) + session.process(np.zeros_like(inp))
        out = np.frombuffer(raw, dtype="<i2").reshape(-1, 4)
        self.assertEqual(np.nonzero(out[:, 0])[0].tolist(), [WINDOW-END, WINDOW-START-1])
        self.assertFalse(out[:, 1:].any())

    def test_wire_and_resampling(self):
        for rate in [44100, 48000]:
            client, server = socket.socketpair()
            def run():
                with server:
                    try:
                        handle(server, FakeModels())
                    except EOFError:
                        pass
            thread = threading.Thread(target=run, daemon=True)
            thread.start()
            with client:
                client.settimeout(4)
                client.sendall(struct.pack("<I", rate))
                self.assertEqual(read_exact(client, 4), b"ZK04")
                client.sendall(bytes(rate * 2 * 40 // 50))
                block = read_exact(client, HOP * 4 * 2)
                self.assertTrue(any(block))
            thread.join(2)
            self.assertFalse(thread.is_alive())


if __name__ == "__main__":
    unittest.main()
