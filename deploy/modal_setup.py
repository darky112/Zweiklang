"""VPS installer invoked by the embedded setup-modal command."""
import contextlib
import getpass
import http.client
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import warnings

APP = "/usr/local/bin/translater"
CONF = Path("/etc/translater/translater.env")
ROOT = Path("/opt/translater")
SOURCE = Path(__file__).resolve().parents[1] / "separator"
RESUME = APP + " setup-modal --connect-only"


class SetupError(Exception):
    pass


def deploy():
    # Runs only inside a transient service. Neither the application account
    # nor root receives the deployment token or runs pip-installed packages.
    if os.geteuid() == 0:
        raise SetupError("Temporäres Dienstkonto fehlt.")
    with tempfile.TemporaryDirectory(dir="/tmp") as work:
        python = str(Path(work) / "venv/bin/python")
        env = dict(HOME=work, PATH="/usr/bin:/bin", LANG="C.UTF-8",
                   TERM="xterm", PYTHONDONTWRITEBYTECODE="1")

        def run(*cmd):
            subprocess.run(cmd, check=True, env=env, cwd=SOURCE)

        run("/usr/bin/python3", "-m", "venv", str(Path(work) / "venv"))
        run(python, "-m", "pip", "install", "--quiet", "--disable-pip-version-check", "modal==1.7.0")
        print("Den Anmeldelink im Browser öffnen und den Workspace mit zweiklang-download wählen.", flush=True)
        run(python, "-m", "modal", "token", "new", "--expires-in", "1h")
        print("Modelle auf Modal vorbereiten …", flush=True)
        run(python, "-m", "modal", "run", "modal_app.py::prepare")
        print("GPU-Funktion veröffentlichen. Die HTTPS-Adresse der Funktion separate kopieren.", flush=True)
        run(python, "-m", "modal", "deploy", "modal_app.py")


def endpoint(value):
    match = re.fullmatch(r"(?:https://)?([a-z0-9][a-z0-9-]{0,61}[a-z0-9](?:\.eu-west)?\.modal\.run)/?", value.strip())
    if not match:
        raise SetupError("Bitte nur die eigene HTTPS-Adresse auf .modal.run ohne Pfad verwenden.")
    return match[1]


def credentials():
    host = endpoint(input("Adresse der eigenen Modal-Funktion separate: "))
    print("In Modal unter Settings > Proxy Tokens ein Token für dieselbe Umgebung erstellen.")
    warnings.simplefilter("error", getpass.GetPassWarning)
    key = getpass.getpass("Proxy Token ID (verdeckt): ").strip()
    secret = getpass.getpass("Proxy Token Secret (verdeckt): ").strip()
    if not all(re.fullmatch(r"[a-zA-Z0-9_.=+/-]{1,512}", v) for v in (key, secret)):
        raise SetupError("Ungültige Eingabe. Bitte Proxy Token ID und Secret prüfen.")
    return dict(MODAL_HOST=host, MODAL_PROXY_KEY=key, MODAL_PROXY_SECRET=secret)


def configured(original, proxy):
    # Preserve unrelated variables and custom quotas without evaluating any
    # shell syntax or printing the existing environment.
    values = dict(proxy, MODAL_ENABLE="1")
    if not re.search(r"(?m)^[ \t]*MODAL_MONTHLY_MINUTES[ \t]*=", original):
        values["MODAL_MONTHLY_MINUTES"] = "1800"
    lines = [line for line in original.splitlines() if line.partition("=")[0].strip() not in values]
    return "\n".join(lines + [f"{k}={v}" for k, v in values.items()]) + "\n"


def replace_env(text):
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=CONF.parent, delete=False) as tmp:
        path = Path(tmp.name)
        try:
            tmp.write(text)
            tmp.flush()
            os.fsync(tmp.fileno())
            tmp.close()
            os.replace(path, CONF)
        finally:
            path.unlink(missing_ok=True)


def restart(host):
    subprocess.run(["/usr/bin/systemctl", "restart", "translater.service"], check=True, timeout=110)
    for _ in range(20):
        conn = http.client.HTTPConnection("127.0.0.1", 8080, timeout=1)
        try:
            conn.request("GET", "/healthz", headers={"Host": host})
            if conn.getresponse().status == 204:
                return
        except (OSError, http.client.HTTPException):
            pass
        finally:
            conn.close()
        time.sleep(0.5)
    raise SetupError("Gesundheitsprüfung fehlgeschlagen.")


def activate(proxy, host):
    old = CONF.read_text(encoding="utf-8")
    new = configured(old, proxy)
    try:
        replace_env(new)
        restart(host)
    except BaseException:
        print("Aktivierung fehlgeschlagen. Vorherige Konfiguration wird wiederhergestellt.")
        replace_env(old)
        restart(host)
        raise


@contextlib.contextmanager
def locked(name):
    import fcntl
    with (ROOT / name).open("r") as file:
        try:
            fcntl.flock(file, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SetupError("Gespräch oder Update aktiv. Bitte später erneut versuchen.") from None
        yield


def setup(connect_only):
    if os.geteuid() != 0 or not sys.stdin.isatty():
        raise SetupError("Interaktive Root-SSH-Sitzung erforderlich.")
    if not CONF.is_file() or CONF.is_symlink() or not (ROOT / "streams.lock").is_file():
        raise SetupError("Die Zweiklang-Installation mit systemd-Updater fehlt.")
    host = (CONF.parent / "update.conf").read_text().splitlines()[1]
    if not connect_only:
        print("Modal kann Guthaben und zusätzliche Kosten verbrauchen. Budget und Secret zweiklang-download prüfen.")
        if input("Modelle laden und zweiklang-t4 auf Modal bereitstellen? [ja/Nein] ").strip().lower() != "ja":
            return
        if subprocess.run(["/usr/bin/python3", "-I", "-m", "ensurepip", "--version"],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode:
            raise SetupError("Bitte apt-get update && apt-get install -y python3-venv ausführen und erneut starten.")
        subprocess.run(["/usr/bin/systemd-run", "--pty", "--wait", "--collect", "--quiet",
                        "-p", "DynamicUser=yes", "-p", "PrivateTmp=yes", "-p", "ProtectHome=yes",
                        "-p", "LimitCORE=0", "-p", "RuntimeMaxSec=3600",
                        "/usr/bin/python3", "-I", "-B", str(Path(__file__).resolve()), "--deploy"], check=True)
    print("Zum späteren Verbinden ohne neues Deployment:", RESUME)
    proxy = credentials()
    print("Der Test startet eine verfügbare GPU im EWR mit künstlichen Signalen. Auch teure Karten sind möglich. Verbindungsaufbau bis zu 240 Sekunden.")
    if input("GPU-Test starten? [ja/Nein] ").strip().lower() != "ja":
        return
    with locked("streams.lock"):
        subprocess.run([APP, "check-modal"], user="translater", group="translater", extra_groups=[],
                       env=dict(proxy, LANG="C.UTF-8"), cwd="/", timeout=315, check=True)
    if input("Test bestanden. GPU-Option freischalten und Zweiklang neu starten? [ja/Nein] ").strip().lower() != "ja":
        return
    with locked("update.lock"), locked("streams.lock"):
        activate(proxy, host)
    print("Zweiklang antwortet mit HTTP 204. Als Admin im Live-Modus Stimmen trennen und für den GPU-Test Immer Modal wählen.")


if __name__ == "__main__":
    try:
        if sys.argv[1:] == ["--deploy"]:
            deploy()
        else:
            setup(sys.argv[1:] == ["--connect-only"])
    except subprocess.CalledProcessError:
        sys.exit("Der aufgerufene Dienst meldet einen Fehler. Siehe Meldung oben.")
    except SetupError as exc:
        sys.exit(str(exc))
    except (KeyboardInterrupt, EOFError):
        sys.exit("Abgebrochen.")
    except Exception as exc:
        sys.exit("Einrichtung fehlgeschlagen (" + type(exc).__name__ + "). Bitte die letzte Phase prüfen.")
