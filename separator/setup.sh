#!/usr/bin/env bash
# First installation on a Zweiklang VPS. No change to the Go app's mode or keys.
set -euo pipefail
umask 022
src=$(cd -- "$(dirname -- "$0")" && pwd)
cd /
user=translater-separator
dir=/opt/translater-separator
home=/var/lib/translater-models
python=$dir/venv/bin/python
unit=translater-separator.service

[[ $EUID -eq 0 ]] || { echo "Als root in der SSH-Sitzung ausführen."; exit 1; }
id translater >/dev/null
run_worker() {
    runuser -u "$user" -- env -i HOME="$home" PATH=/usr/bin:/bin LANG=C.UTF-8 \
        HF_HOME="$home/hf" PYANNOTE_CACHE="$home/pyannote" ECAPA_DIR="$home/ecapa" \
        HF_HUB_DISABLE_TELEMETRY=1 PYANNOTE_METRICS_ENABLED=0 HF_HUB_DOWNLOAD_TIMEOUT=90 \
        OMP_NUM_THREADS=2 OPENBLAS_NUM_THREADS=1 DEVICE=cpu "$@"
}

install_worker() {
    [[ $(uname -m) == x86_64 ]] && python3 -c 'import sys; assert sys.version_info[:2] == (3,12)' ||
        { echo "Dieses CPU-Paket ist für x86_64 und Python 3.12 vorbereitet."; exit 1; }
    if [[ -f /etc/systemd/system/$unit ]] || systemctl is-active --quiet "$unit"; then
        echo "Dienst bereits installiert. Verwende check oder prüfe bestehende Installation."
        exit 1
    fi
    apt-get update
    apt-get install -y --no-install-recommends python3-venv python3-dev build-essential \
        libsndfile1 libgomp1 ffmpeg ca-certificates
    if ! id "$user" >/dev/null 2>&1; then
        useradd --system --user-group --home-dir "$home" --shell /usr/sbin/nologin "$user"
    fi
    install -d -m 0755 "$dir"
    install -d -o "$user" -g "$user" -m 0700 "$home" "$dir/venv"
    install -m 0644 "$src"/{worker.py,test_worker.py,requirements.txt,translater-separator.service} "$dir/"
    run_worker python3 -m venv "$dir/venv"
    run_worker "$python" -m pip install --upgrade pip 'setuptools<81' wheel
    run_worker "$python" -m pip install --extra-index-url https://download.pytorch.org/whl/cpu \
        torch==2.6.0+cpu torchaudio==2.6.0+cpu
    run_worker "$python" -m pip install -r "$dir/requirements.txt"
    run_worker "$python" -m pip check
    run_worker "$python" -B -m unittest discover -s "$dir" -p test_worker.py -v
    run_worker "$python" -B -c 'from pyannote.audio import Model; from pyannote.audio.models.separation.ToTaToNet import ToTaToNet; from speechbrain.inference.speaker import EncoderClassifier'
}

benchmark() {
    run_worker env HF_HUB_OFFLINE=1 TRANSFORMERS_OFFLINE=1 "$python" -B "$dir/worker.py" benchmark
}

check_socket() {
    # Exercise the same socket permissions, handshake and 48 kHz frame size as the Go client.
    runuser -u translater -- /usr/bin/python3 -I - <<'PY'
import socket, struct
with socket.socket(socket.AF_UNIX) as client:
    client.settimeout(4)
    client.connect("/run/translater-separator/audio.sock")
    client.sendall(struct.pack("<I", 48000))
    if client.recv(4, socket.MSG_WAITALL) != b"ZK04":
        raise SystemExit("Unerwartete Antwort des Trenndiensts.")
    client.sendall(bytes(38400 * 2))
    if len(client.recv(12800 * 4 * 2, socket.MSG_WAITALL)) != 12800 * 4 * 2:
        raise SystemExit("Vierkanal-Test fehlgeschlagen.")
print("Bereit. Der App-Benutzer hat vier PCM-Kanäle empfangen.")
PY
}

case "${1:-install}" in
    install)
        install_worker
        echo "Pakete und Vorprüfung abgeschlossen. Weiter mit prepare."
        ;;
    prepare)
        [[ -t 0 ]] || { echo "Interaktive SSH-Sitzung erforderlich."; exit 1; }
        run_worker "$python" -B "$dir/worker.py" prepare
        ;;
    benchmark)
        benchmark
        ;;
    start)
        if systemctl is-active --quiet "$unit"; then
            check_socket
            exit 0
        fi
        echo "Offline-Leistungstest vor dem Start"
        benchmark
        install -m 0644 "$dir/$unit" "/etc/systemd/system/$unit"
        systemctl daemon-reload
        systemd-analyze verify "/etc/systemd/system/$unit"
        systemctl start "$unit"
        for attempt in {1..90}; do
            systemctl is-active --quiet "$unit" || break
            if [[ -S /run/translater-separator/audio.sock ]]; then
                check_socket
                systemctl enable "$unit"
                exit 0
            fi
            sleep 1
        done
        echo "Start fehlgeschlagen. Prüfe journalctl -u translater-separator -n 30 --no-pager"
        exit 1
        ;;
    check)
        check_socket
        ;;
    *)
        echo "Aufruf: bash setup.sh [install|prepare|benchmark|start|check]"
        exit 2
        ;;
esac
