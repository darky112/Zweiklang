"""Experimental speaker separation. The local service uses a private Unix socket."""
from itertools import permutations
import os
from pathlib import Path
import socket
import struct

import numpy as np
from scipy.signal import resample_poly

RATE = 16000
WINDOW = 5 * RATE
HOP = 12800  # 800 ms
LOOKAHEAD = 6400
END = WINDOW - LOOKAHEAD
START = END - HOP
TRACKS = 4
SOCKET = Path("/run/translater-separator/audio.sock")


def normalized(vector):
    return vector / max(float(np.linalg.norm(vector)), 1e-8)


class Models:
    def __init__(self, token=None):
        import torch
        from pyannote.audio import Model
        from speechbrain.inference.speaker import EncoderClassifier

        self.torch = torch
        self.device = os.getenv("DEVICE", "cpu")
        self.separator = Model.from_pretrained("pyannote/separation-ami-1.0", use_auth_token=token)
        if self.separator is None:
            raise RuntimeError("Modell fehlt. Freigabe und lokalen Modellcache prüfen.")
        self.separator.to(self.device).eval()
        self.encoder = EncoderClassifier.from_hparams(
            source="speechbrain/spkrec-ecapa-voxceleb",
            savedir=os.environ["ECAPA_DIR"], run_opts={"device": self.device})
        self.encoder.mods.eval()

    def separate(self, wave):
        with self.torch.inference_mode():
            x = self.torch.from_numpy(wave).to(self.device)[None, None, :]
            activity, sources = self.separator(x)
            return activity[0].cpu().numpy(), sources[0].cpu().numpy()

    def embed(self, wave):
        with self.torch.inference_mode():
            x = self.torch.from_numpy(wave).to(self.device)[None, :]
            return normalized(self.encoder.encode_batch(x).flatten().cpu().numpy())


class Conversation:
    """Track local source permutations by overlap and short-lived voice embeddings."""
    def __init__(self, models):
        self.models = models
        self.wave = np.zeros(WINDOW, np.float32)
        self.previous = np.zeros((WINDOW, TRACKS), np.float32)
        self.profiles = [None] * TRACKS
        self.used = set()

    def process(self, samples):
        self.wave[:-HOP] = self.wave[HOP:]
        self.wave[-HOP:] = samples
        activity, sources = self.models.separate(self.wave)
        if (sources.shape != (WINDOW, 3) or activity.ndim != 2 or activity.shape[1] != 3
                or not np.isfinite(sources).all() or not np.isfinite(activity).all()):
            raise ValueError("invalid inference")
        # A local source number can change on every window. Match the shared
        # context before committing just the new interval to the recognizer.
        grid = (np.arange(len(activity)) + 0.5) * WINDOW / len(activity)
        signals, embeddings, scores, signs = [], [], [], []
        for i in range(3):
            probability = np.interp(np.arange(WINDOW), grid, activity[:, i])
            if np.count_nonzero(probability[START:END] >= 0.5) < 320:
                continue
            gate = np.clip((probability - 0.3) / 0.2, 0, 1)
            signal = (sources[:, i] * gate).astype(np.float32)
            voiced = signal[probability >= 0.55]
            embedding = self.models.embed(voiced) if len(voiced) >= RATE else None
            shared = normalized(signal[:-HOP])
            row, polarities = [], []
            for track in range(TRACKS):
                overlap = float(shared @ normalized(self.previous[HOP:, track]))
                profile = self.profiles[track]
                similarity = (float(embedding @ profile)
                              if embedding is not None and profile is not None else 0)
                # Prefer a free slot to a weak voice match. Values are heuristic.
                row.append(2 * abs(overlap) + similarity + (0.35 if track not in self.used else 0))
                polarities.append(-1 if overlap < -0.3 else 1)
            signals.append(signal)
            embeddings.append(embedding)
            scores.append(row)
            signs.append(polarities)

        mapping = max(permutations(range(TRACKS), len(signals)),
                      key=lambda order: sum(scores[i][t] for i, t in enumerate(order)))
        self.previous.fill(0)
        for i, track in enumerate(mapping):
            self.used.add(track)
            self.previous[:, track] = signals[i] * signs[i][track]
            profile = self.profiles[track]
            embedding = embeddings[i]
            if embedding is not None:
                if profile is None:
                    self.profiles[track] = embedding
                elif float(profile @ embedding) > 0.35:
                    self.profiles[track] = normalized(0.8 * profile + 0.2 * embedding)
        block = self.previous[START:END]
        return np.rint(np.clip(block, -1, 1) * 32767).astype("<i2").tobytes()


def read_exact(conn, count):
    data = bytearray()
    while len(data) < count:
        part = conn.recv(count - len(data))
        if not part:
            raise EOFError
        data.extend(part)
    return data


def handle(conn, models):
    conn.settimeout(12)
    rate, = struct.unpack("<I", read_exact(conn, 4))
    if rate < 8000 or rate > 96000 or rate % 50:
        return
    session = Conversation(models)
    conn.sendall(b"ZK04")
    while True:
        raw = read_exact(conn, 2 * rate * 40 // 50)
        samples = np.frombuffer(raw, dtype="<i2").astype(np.float32) / 32768
        converted = resample_poly(samples, RATE, rate)
        conn.sendall(session.process(converted))


def serve():
    models = Models()
    # Initialize kernels before admitting an actual stream.
    models.separate(np.zeros(WINDOW, np.float32))
    models.embed(np.zeros(RATE, np.float32))
    SOCKET.unlink(missing_ok=True)
    with socket.socket(socket.AF_UNIX) as server:
        server.bind(str(SOCKET))
        # Only the worker and the Go app's group can connect.
        SOCKET.chmod(0o660)
        server.listen(1)
        while True:
            conn, _ = server.accept()
            with conn:
                try:
                    handle(conn, models)
                except (OSError, EOFError):
                    pass
                except Exception:
                    print("Stimmtrennung fehlgeschlagen", flush=True)


def benchmark():
    """Approximate compute cost with all three encoders active, no user audio."""
    from time import perf_counter
    models = Models()
    rng = np.random.default_rng(42)
    test = rng.normal(0, 0.05, WINDOW).astype(np.float32)
    timings = []
    for step in range(11):
        begin = perf_counter()
        scores, sources = models.separate(test)
        if sources.shape != (WINDOW, 3) or scores.shape[1] != 3:
            raise RuntimeError("Unerwartetes Modellformat")
        for _ in range(3):
            models.embed(test)
        if step:
            timings.append(perf_counter() - begin)
    p90 = sorted(timings)[8]
    print(f"Modelltest mit Rauschen, p90 für 800 ms Audio: {p90*1000:.0f} ms")
    if p90 >= HOP / RATE:
        raise SystemExit("Keine Zeitreserve für Echtzeit. Hardware und DEVICE prüfen.")


if __name__ == "__main__":
    import argparse
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=["prepare", "benchmark", "serve"], default="serve", nargs="?")
    action = parser.parse_args().action
    if action == "prepare":
        from getpass import getpass
        import sys
        import warnings
        from getpass import GetPassWarning
        if not sys.stdin.isatty():
            raise SystemExit("Bitte prepare in einer interaktiven SSH-Sitzung ausführen.")
        warnings.simplefilter("error", GetPassWarning)
        token = getpass("Hugging Face Lesetoken: ").strip()
        if not token:
            raise SystemExit("Kein Lesetoken eingegeben.")
        Models(token)
        print("Modelle geladen.")
    elif action == "benchmark":
        benchmark()
    else:
        serve()
