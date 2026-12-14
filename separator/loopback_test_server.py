"""Only launched by the Go integration test. No Modal SDK, GPU, microphone or keys."""
import socket

import uvicorn

from gpu_socket import service
from test_worker import FakeModels


def main():
    class Synthetic(FakeModels):
        def embed(self, wave):
            # The benchmark also exercises three encoder calls on seeded noise.
            return None

        def separate(self, wave):
            self.order = self.order[1:] + self.order[:1]
            return super().separate(wave)

    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        sock.listen()
        print(sock.getsockname()[1], flush=True)
        config = uvicorn.Config(service(Synthetic(), "NVIDIA L4"), interface="asgi3", ws="websockets-sansio",
                                log_level="error", access_log=False)
        uvicorn.Server(config).run(sockets=[sock])


if __name__ == "__main__":
    main()
