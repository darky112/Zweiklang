"""Optional private T4 deployment. Importing the module never starts a GPU."""
from pathlib import Path
import modal

HERE = Path(__file__).resolve().parent
app = modal.App("zweiklang-t4")
cache = modal.Volume.from_name("zweiklang-models-v1", create_if_missing=True)
image = (
    modal.Image.debian_slim(python_version="3.12")
    .apt_install("ffmpeg", "libsndfile1", "libgomp1", "build-essential")
    .pip_install("setuptools<81", "wheel")
    .pip_install_from_requirements(str(HERE / "requirements.txt"))
    .run_commands("python -m pip check")
    .env({
        "HF_HOME": "/models/hf", "PYANNOTE_CACHE": "/models/pyannote",
        "ECAPA_DIR": "/models/ecapa", "HF_HUB_DISABLE_TELEMETRY": "1",
        "PYANNOTE_METRICS_ENABLED": "0", "HF_HUB_DOWNLOAD_TIMEOUT": "90",
        "OMP_NUM_THREADS": "1", "OPENBLAS_NUM_THREADS": "1",
    })
    .add_local_file(HERE / "worker.py", "/root/worker.py")
    .add_local_file(HERE / "gpu_socket.py", "/root/gpu_socket.py")
)


@app.function(image=image, volumes={"/models": cache}, region="eu", routing_region="eu-west",
              secrets=[modal.Secret.from_name("zweiklang-download")], timeout=900)
def prepare():
    """Only this CPU job receives the read token. Never write user data here."""
    import os
    from worker import Models
    Models(os.environ["HF_READ_TOKEN"])
    cache.commit()


@app.function(image=image, volumes={"/models": cache}, region="eu", routing_region="eu-west",
              gpu="T4", cpu=1, memory=4096, min_containers=0, max_containers=1,
              scaledown_window=15, timeout=7500, startup_timeout=180,
              env={"DEVICE": "cuda", "HF_HUB_OFFLINE": "1", "TRANSFORMERS_OFFLINE": "1"})
@modal.asgi_app(requires_proxy_auth=True)
def separate():
    import numpy as np
    import torch
    from worker import Models, WINDOW, RATE
    from gpu_socket import service
    if not torch.cuda.is_available() or "T4" not in torch.cuda.get_device_name(0):
        raise RuntimeError("T4 unavailable")
    models = Models()
    models.separate(np.zeros(WINDOW, np.float32))
    models.embed(np.zeros(RATE, np.float32))
    return service(models)
