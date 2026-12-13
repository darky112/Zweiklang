#!/usr/bin/env bash
# Run once from the verified bootstrap bundle on a fresh Ubuntu VPS.
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")/.."
if [[ $EUID -ne 0 || $# -lt 2 || $# -gt 3 ]]; then
    echo "Aufruf als root: bash deploy/setup.sh OWNER/REPO DOMAIN [BRANCH]" >&2
    exit 2
fi
repo=$1
host=$2
branch=${3:-main}
[[ $repo =~ ^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$ && $repo != *.git ]] || { echo "GitHub-Name als OWNER/REPO ohne .git angeben."; exit 2; }
[[ $host =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?\.[a-z]{2,}$ ]] || { echo "Nur den DNS-Namen ohne https:// angeben."; exit 2; }
[[ $branch =~ ^[a-zA-Z0-9][a-zA-Z0-9._/-]*$ ]] && git check-ref-format --branch "$branch" >/dev/null || { echo "Branch ungültig."; exit 2; }
for tool in git go node tar ssh-keygen python3 systemctl; do
    command -v "$tool" >/dev/null || { echo "Fehlendes Paket: $tool"; exit 1; }
done
if [[ -e /etc/translater/update.conf || -e /etc/translater/translater.env || -e /usr/local/bin/translater || -L /usr/local/bin/translater ]]; then
    echo "Vorhandene Installation erkannt. Einrichtung abgebrochen, keine Konfiguration überschrieben." >&2
    exit 1
fi

for name in translater translater-fetch translater-build; do
    if ! id "$name" >/dev/null 2>&1; then
        useradd --system --user-group --home-dir "/var/lib/$name" --shell /usr/sbin/nologin "$name"
    fi
    install -d -o "$name" -g "$name" -m 0700 "/var/lib/$name"
done
install -d -o root -g translater -m 0750 /etc/translater
install -d -m 0755 /opt/translater /opt/translater/releases /etc/systemd/system/translater.service.d
install -d -m 0700 /var/backups/translater
install -m 0644 /dev/null /opt/translater/streams.lock
install -m 0644 translater.service deploy/translater-update.service deploy/translater-update.timer /etc/systemd/system/
printf '[Service]\nEnvironment=STREAM_LOCK_FILE=/opt/translater/streams.lock\n' > /etc/systemd/system/translater.service.d/update.conf
install -m 0755 deploy/update.py /usr/local/sbin/translater-update

keydir=/var/lib/translater-fetch
if [[ ! -e $keydir/github ]]; then
    runuser -u translater-fetch -- ssh-keygen -q -t ed25519 -N '' -C zweiklang-readonly -f "$keydir/github"
fi
# Pinned GitHub host key from docs.github.com (see deployment guide).
printf '%s\n' 'github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl' > /opt/translater/known_hosts
chmod 0644 /opt/translater/known_hosts
sed "s/dolmetscher.example.org/$host/g" Caddyfile > /etc/translater/Caddyfile.new
sed "s/dolmetscher.example.org/$host/g" .env.example > /etc/translater/translater.env
printf '%s\n' "$repo" "$host" "$branch" > /etc/translater/update.conf
systemctl daemon-reload
echo "Öffentlichen Schlüssel unter GitHub → Settings → Deploy keys ohne Schreibrecht hinzufügen:"
runuser -u translater-fetch -- cat "$keydir/github.pub"
echo "Danach: sudo /usr/local/sbin/translater-update"
