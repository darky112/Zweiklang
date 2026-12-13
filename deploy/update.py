#!/usr/bin/python3 -I
"""Root-installed controller. Repository commands run as dedicated non-root users."""
import argparse
import contextlib
import http.client
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time

ROOT = Path("/opt/translater")
BIN = Path("/usr/local/bin/translater")
BACKUPS = Path("/var/backups/translater")
DB = Path("/var/lib/translater/translater.db")
CONFIG = Path("/etc/translater/update.conf")
FETCH = "translater-fetch"
BUILD = "translater-build"


@contextlib.contextmanager
def lock(name):
    import fcntl
    with (ROOT / name).open("a") as file:
        try:
            fcntl.flock(file, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            yield False
        else:
            yield True


def run(user, args, *, cwd=None, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, timeout=300):
    home = "/var/lib/" + user
    env = {"HOME": home, "PATH": "/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin",
           "LANG": "C.UTF-8"}
    if user == FETCH:
        env.update(GIT_TERMINAL_PROMPT="0", GIT_SSH_COMMAND=(
            "ssh -F /dev/null -i /var/lib/translater-fetch/github -o IdentitiesOnly=yes "
            "-o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=15 "
            "-o UserKnownHostsFile=/opt/translater/known_hosts -o GlobalKnownHostsFile=/dev/null"))
    if user == BUILD:
        env.update(CGO_ENABLED="0", GOTOOLCHAIN="auto", GOMAXPROCS="2")
    return subprocess.run(args, cwd=cwd or home, user=user, group=user, extra_groups=[],
                          env=env, stdin=stdin, stdout=stdout, stderr=subprocess.DEVNULL,
                          check=True, timeout=timeout).stdout


def git(*args, **kwargs):
    return run(FETCH, ["git", "--git-dir=repo", *args], **kwargs)


def revision(value):
    if not re.fullmatch("[a-f0-9]{40}", value):
        raise ValueError("commit")
    return value


def fetch(repo, branch):
    git("init", "--bare", "-q")
    git("fetch", "--no-tags", "--depth=1", "-q", f"git@github.com:{repo}.git",
        f"+refs/heads/{branch}:refs/heads/production", timeout=90)
    return revision(git("rev-parse", "--verify", "refs/heads/production^{commit}",
                        stdout=subprocess.PIPE).decode().strip())


def binary(sha):
    return ROOT / "releases" / revision(sha)


def build(sha):
    print("Prüfe und baue", sha, flush=True)
    with tempfile.TemporaryDirectory() as work, tempfile.TemporaryFile() as archive:
        git("archive", "--format=tar", sha, stdout=archive)
        archive.seek(0)
        shutil.chown(work, user=BUILD, group=BUILD)
        run(BUILD, ["tar", "-xf", "-"], cwd=work, stdin=archive)
        for args in (["go", "test", "-count=1", "-mod=readonly", "./..."],
                     ["go", "vet", "-mod=readonly", "./..."],
                     ["node", "--test", "tests/audio.cjs"],
                     ["go", "build", "-mod=readonly", "-trimpath", "-o", "zweiklang.out", "."]):
            print(" ".join(args), flush=True)
            run(BUILD, args, cwd=work, timeout=600)
        # Only the builder opens paths inside the checkout, including the output file.
        tmp = ROOT / "releases" / ".candidate"
        with tmp.open("wb") as file:
            run(BUILD, ["cat", "zweiklang.out"], cwd=work, stdout=file, timeout=30)
        tmp.chmod(0o755)
        tmp.replace(binary(sha))


def backup():
    if not DB.exists():
        return
    tmp = BACKUPS / ".snapshot"
    with tmp.open("wb") as file:
        run("translater", ["/usr/bin/python3", "-I", "-c",
            "import sqlite3,sys; db=sqlite3.connect(sys.argv[1],uri=True); "
            "sys.stdout.buffer.write(db.serialize())", DB.as_uri() + "?mode=ro"], stdout=file)
    tmp.replace(BACKUPS / f"{time.time_ns()}.db")


def service(action):
    subprocess.run(["/usr/bin/systemctl", action, "translater.service"], check=True,
                   timeout=100, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def start(host):
    service("start")
    for _ in range(20):
        connection = http.client.HTTPConnection("127.0.0.1", 8080, timeout=1)
        try:
            connection.request("GET", "/healthz", headers={"Host": host})
            if connection.getresponse().status == 204:
                service("is-active")
                return
        except (OSError, http.client.HTTPException):
            pass
        finally:
            connection.close()
        time.sleep(0.5)
    raise RuntimeError("health")


def switch(sha):
    tmp = BIN.with_name(".translater-next")
    tmp.unlink(missing_ok=True)
    tmp.symlink_to(binary(sha))
    tmp.replace(BIN)


def current():
    if BIN.is_symlink():
        sha = BIN.readlink().name
        if BIN.readlink() == binary(sha) and BIN.is_file():
            return sha
        raise RuntimeError("invalid link")
    if BIN.exists():
        raise RuntimeError("unmanaged binary")
    return None


def activate(host, old, new):
    service("stop")
    try:
        backup()
        switch(new)
        start(host)
    except Exception:
        print("Aktivierung fehlgeschlagen. Stelle vorherigen Zustand wieder her.", flush=True)
        service("stop")
        if old:
            switch(old)
            start(host)
            print("Vorherige Version wieder aktiv.", flush=True)
        else:
            BIN.unlink(missing_ok=True)
        raise


def prune(keep):
    for path in (ROOT / "releases").iterdir():
        if re.fullmatch("[a-f0-9]{40}", path.name) and path.name not in keep:
            path.unlink()
    snapshots = sorted(p for p in BACKUPS.iterdir() if re.fullmatch(r"[0-9]+\.db", p.name))
    for path in snapshots[:-7]:
        path.unlink()


def update(rollback=False, retry=False):
    repo, host, branch = CONFIG.read_text().splitlines()
    old = current()
    previous = ROOT / "previous"
    blocked = ROOT / "blocked"
    if rollback:
        target = revision(previous.read_text().strip())
        if not old or old == target or not binary(target).is_file():
            raise RuntimeError("rollback")
    else:
        print("Prüfe GitHub-Branch", branch, flush=True)
        target = fetch(repo, branch)
        if target == old:
            return
        if not retry and blocked.exists() and blocked.read_text() == target:
            print("Version gesperrt. Neuer Commit oder --retry erforderlich.")
            return
        if not binary(target).exists() or retry:
            with lock("streams.lock") as idle:
                if not idle:
                    print("Gespräch aktiv. Build verschoben.")
                    return
            try:
                build(target)
            except Exception:
                blocked.write_text(target)
                raise
    with lock("streams.lock") as idle:
        if not idle:
            print("Gespräch aktiv. Wechsel verschoben.")
            return
        print("Aktiviere", target, flush=True)
        blocked.write_text(target)
        activate(host, old, target)
        if old:
            previous.write_text(old)
        if rollback:
            blocked.write_text(old)
        else:
            blocked.unlink(missing_ok=True)
    print("Aktiv", target, flush=True)
    prune({old, target})


def main():
    parser = argparse.ArgumentParser()
    flags = parser.add_mutually_exclusive_group()
    flags.add_argument("--rollback", action="store_true")
    flags.add_argument("--retry", action="store_true")
    args = parser.parse_args()
    os.umask(0o077)
    os.chdir("/")
    with lock("update.lock") as acquired:
        if acquired:
            update(args.rollback, args.retry)
        else:
            print("Ein Update läuft bereits.")


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print("Update fehlgeschlagen.", type(error).__name__, file=sys.stderr)
        sys.exit(1)
