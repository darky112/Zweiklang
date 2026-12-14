"""Bounded binary ASGI protocol, one Conversation for each WebSocket."""
import asyncio
import struct
import numpy as np
from scipy.signal import resample_poly
from worker import Conversation, RATE, WINDOW, HOP


def service(models, device=""):
    async def app(scope, receive, send):
        if scope["type"] == "lifespan":
            while True:
                event = await receive()
                await send({"type": event["type"] + ".complete"})
                if event["type"] == "lifespan.shutdown":
                    return
        if scope["type"] != "websocket":
            await send({"type": "http.response.start", "status": 404, "headers": []})
            await send({"type": "http.response.body", "body": b""})
            return
        if (await receive())["type"] != "websocket.connect" or scope["path"] != "/separate":
            await send({"type": "websocket.close", "code": 1008})
            return
        await send({"type": "websocket.accept"})

        async def read():
            event = await asyncio.wait_for(receive(), 12)
            if event["type"] == "websocket.disconnect":
                raise EOFError
            if event["type"] != "websocket.receive" or event.get("bytes") is None:
                raise ValueError
            return event["bytes"]

        try:
            hello = await read()
            probe = hello == b"TEST"
            if probe:
                rate = 48000
                noise = np.random.default_rng(42).normal(0, 0.05, WINDOW).astype(np.float32)
            elif len(hello) == 8 and hello[:4] == b"ZK05":
                rate, = struct.unpack("<I", hello[4:])
                if not 8000 <= rate <= 96000 or rate % 50:
                    raise ValueError
            else:
                raise ValueError
            session = Conversation(models)
            ack = b"ZK05"
            if device and scope.get("query_string") == b"device=1":
                ack += device.encode("ascii")[:96]
            await send({"type": "websocket.send", "bytes": ack})
            for _ in range(10 if probe else 9000):
                raw = await read()
                if len(raw) != 2 * rate * HOP // RATE:
                    raise ValueError
                if probe:
                    # Reproduce the heavy case, independently of speech detection.
                    scores, sources = models.separate(noise)
                    if sources.shape != (WINDOW, 3) or scores.ndim != 2 or scores.shape[1] != 3:
                        raise ValueError
                    for _ in range(3):
                        models.embed(noise)
                    reply = bytes(HOP * 8)
                else:
                    wave = np.frombuffer(raw, dtype="<i2").astype(np.float32) / 32768
                    reply = session.process(resample_poly(wave, RATE, rate))
                await send({"type": "websocket.send", "bytes": reply})
        except (EOFError, OSError):
            return
        except Exception:
            # Do not expose input or model exceptions in endpoint logs.
            await send({"type": "websocket.close", "code": 1011})
            return
        await send({"type": "websocket.close", "code": 1000})
    return app
