# Zweiklang auf einem frischen Ubuntu-VPS

Vorgesehen für Ubuntu 24.04 LTS mit systemd, einer eigenen Subdomain und einem privaten [GitHub-Repo](https://github.com/darky112/Zweiklang). Der Server prüft etwa alle drei Minuten den Branch `main`. Er lädt Änderungen mit einem Leseschlüssel, prüft den Code und baut die App auf seiner eigenen CPU. GitHub braucht keinen Zugang zum VPS. Es gibt keinen Webhook, keinen Tunnel und keinen GitHub-Actions-Job.

Nur vertrauenswürdige Personen dürfen den produktiven Branch ändern. Wer dort Code einchecken kann, kann die laufende App und damit den Zugriff auf ihre Daten und API-Zugänge verändern. GitHub-Konto mit Zwei-Faktor-Anmeldung schützen und den Branch nach Möglichkeit mit Reviews absichern.

## 1. Einmalig von Windows nach GitHub

Im Projektordner in PowerShell ausführen. `origin` ist in diesem Arbeitsverzeichnis bereits eingetragen. Bei der Aufforderung von Git Credential Manager selbst im Browser anmelden. Passwort, Einmalcodes und Token bleiben bei dir.

```powershell
git remote -v
git ls-remote --symref origin HEAD 'refs/heads/*'
$LASTEXITCODE
```

Erwartetes Ziel ist `https://github.com/darky112/Zweiklang.git`. Fehlt das Ziel in einem anderen Arbeitsverzeichnis, einmal `git remote add origin https://github.com/darky112/Zweiklang.git` ausführen. Auf GitHub die Sichtbarkeit **Private** prüfen.

**Nur bei leerem Repo** (keine Ausgabe von `ls-remote`, Exitcode 0) im bisherigen Arbeitsverzeichnis ohne Commits fortfahren. Bei einer Fehlermeldung zuerst die Anmeldung oder die Berechtigung klären. Bei vorhandenen Branches das Repo separat klonen, die unten aufgeführten Projektdateien ohne lokale Daten übernehmen und die Änderungen gegen den vorhandenen Stand prüfen. Keinen Force-Push verwenden.

```powershell
git branch -m main
git add -- .gitattributes .gitignore .env.example '*.go' go.mod go.sum web tests separator deploy README.md Caddyfile translater.service
git diff --cached --stat
git diff --cached --check
```

Die Dateiliste vor dem Commit prüfen. Nur die leere `.env.example` gehört ins Repo. Datenbanken, echte Konfiguration, Schlüssel, Modellgewichte und lokale Programme bleiben auf dem jeweiligen Rechner. Bei Bedarf Git-Name und E-Mail für den Commit lokal konfigurieren.

```powershell
git commit -m "Zweiklang mit Demo, Adminbereich und VPS-Updates"
git push -u origin main
```

## 2. Installationspaket auf den VPS kopieren

Das kleine Paket enthält ausschließlich die sieben genannten Installationsdateien. Es lässt sich bei Bedarf mit diesem Befehl neu erstellen. Die Skripte brauchen LF-Zeilenenden. `BENUTZER` und `SERVER_IP` durch deinen SSH-Zugang ersetzen. Beim ersten Verbinden den SSH-Fingerabdruck mit dem des Servers in der netcup-Konsole vergleichen.

```powershell
tar.exe -czf zweiklang-setup.tar.gz .env.example Caddyfile translater.service deploy/setup.sh deploy/update.py deploy/translater-update.service deploy/translater-update.timer
tar.exe -tzf zweiklang-setup.tar.gz
Get-FileHash .\zweiklang-setup.tar.gz -Algorithm SHA256
scp .\zweiklang-setup.tar.gz BENUTZER@SERVER_IP:~/
ssh BENUTZER@SERVER_IP
```

## 3. Server einmalig einrichten

Die Subdomain im DNS per A-Eintrag auf die IPv4-Adresse legen. Einen AAAA-Eintrag nur bei funktionierendem IPv6 setzen. TCP 80/443 für Caddy freigeben, SSH-Zugang erhalten, Port 8080 bleibt lokal. Ausgehend braucht der Server u. a. SSH zu GitHub auf Port 22 und HTTPS für Go-Downloads. Der Ablauf geht von einem frischen Server mit sudo aus. Bei einer root-Shell kann `sudo` entfallen.

```sh
sha256sum ~/zweiklang-setup.tar.gz
```

Mit dem Windows-Hash vergleichen. Nur wenn er übereinstimmt, weitermachen. In allen folgenden Beispielen **app.example.org** durch die tatsächliche Subdomain ersetzen.

```sh
sudo apt update
sudo apt install -y ca-certificates git openssh-client tar python3 golang-go nodejs caddy curl
mkdir -m 700 ~/zweiklang-setup
cd ~/zweiklang-setup
tar -xzf ~/zweiklang-setup.tar.gz
sudo bash deploy/setup.sh darky112/Zweiklang app.example.org main
```

Das Skript legt die Dienstkonten und die Demo-Konfiguration an. Es erzeugt den SSH-Schlüssel erst auf dem Server. Der letzte ausgegebene öffentliche Schlüssel beginnt mit `ssh-ed25519`. Auf GitHub unter [Zweiklang → Settings → Deploy keys](https://github.com/darky112/Zweiklang/settings/keys) auf **Add deploy key** klicken. Titel etwa „netcup Zweiklang“. Die ganze öffentliche Zeile einfügen, **Allow write access ausgeschaltet lassen** und speichern. [GitHub erklärt Deploy Keys](https://docs.github.com/en/authentication/connecting-to-github-with-ssh/managing-deploy-keys).

Den öffentlichen Teil bei Bedarf erneut mit `sudo cat /var/lib/translater-fetch/github.pub` anzeigen. Die Datei ohne `.pub` bleibt privat. Bei einem Serverwechsel den alten Deploy Key auf GitHub entfernen. Das Setup verwendet den [veröffentlichten GitHub-Hostschlüssel für Ed25519](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/githubs-ssh-key-fingerprints). Bei einem Schlüsselwechsel den neuen Schlüssel dort prüfen und `/opt/translater/known_hosts` aktualisieren.

## 4. Erste Version und Adminzugang

```sh
sudo /usr/local/sbin/translater-update
sudo systemctl is-active translater.service
curl -sS -o /dev/null -w '%{http_code}\n' -H 'Host: app.example.org' http://127.0.0.1:8080/healthz
```

Der erste Build kann mehrere Minuten dauern. Go ab 1.21 kann die in `go.mod` verlangte [Toolchain automatisch laden](https://go.dev/doc/toolchain). Für den Betrieb einen aktuell gepflegten Go-Patchstand auf dem VPS installieren und aktuell halten. Der Build sucht zuerst in `/usr/local/go/bin`. Erst bei `active` und HTTP 204 weitermachen. HTTP 403 bedeutet hier meist, dass die Domain im Host-Header und `ORIGIN` voneinander abweichen.

```sh
sudo systemctl enable translater.service
sudo -u translater env DB_PATH=/var/lib/translater/translater.db /usr/local/bin/translater add-user tisch
sudo -u translater env DB_PATH=/var/lib/translater/translater.db /usr/local/bin/translater make-admin tisch
```

Das Passwort im Terminal zweimal eingeben. Auf dem Server entsteht ein neues Konto. Die lokale Demo-Datenbank wird nicht übertragen.

## 5. HTTPS und automatische Updates einschalten

Die folgenden Befehle ersetzen die Standardseite von Caddy auf einem **frischen, ausschließlich für Zweiklang genutzten Server**. Bei bereits vorhandenen Websites die Site und die globalen Log-Einstellungen manuell mit der vorhandenen Konfiguration zusammenführen. Der globale Block betrifft alle Websites.

```sh
sudo caddy validate --config /etc/translater/Caddyfile.new --adapter caddyfile
sudo cp -an /etc/caddy/Caddyfile /etc/caddy/Caddyfile.vor-zweiklang
sudo install -m 0644 /etc/translater/Caddyfile.new /etc/caddy/Caddyfile
sudo systemctl enable --now caddy
sudo systemctl reload caddy
curl -I https://app.example.org/healthz
```

Nach der Zertifikatsausstellung HTTP 204 prüfen, in Safari `https://app.example.org/` öffnen, anmelden und einen Demo-Dialog starten und stoppen. Dann die [systemd-Zeitsteuerung](https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html) einschalten.

```sh
sudo systemctl enable --now translater-update.timer
systemctl list-timers translater-update.timer
```

Für echte Übersetzungen erst jetzt über **Admin → API-Zugänge** die eigenen Zugangsdaten einrichten und testen. Siehe [Betriebsmodi und Anbieter](../README.md#zugänge-für-tischmodus-und-einzelmodus). Für die [optionale Modal GPU](../separator/MODAL.md#einrichtung-auf-dem-ubuntu-vps-ab-v053) ab v0.5.3 in der Root-SSH-Sitzung `apt-get update && apt-get install -y python3-venv` und anschließend `/usr/local/bin/translater setup-modal` ausführen. Nur für die alternative Trennung auf der VPS-CPU zusätzlich den [experimentellen Trenndienst](../separator/README.md) separat installieren und messen. Die Installationsdateien des Trenndienstes bei Bedarf vom PC mit `scp -r .\separator BENUTZER@SERVER_IP:~/zweiklang-setup/` übertragen, vorher die Dateiliste prüfen.

## 6. Spätere Änderungen

Auf dem PC Änderungen prüfen und die gewünschten Dateien auswählen. Beispiel für eine Änderung an der Startseite auf `main` mit eingerichtetem Upstream:

```powershell
git status
git add -- web/index.html
git diff --cached
git commit -m "Startseite aktualisieren"
git push
```

Der Timer übernimmt den neuesten Commit auf dem konfigurierten Branch. Wer lieber manuell freigibt, lässt den Timer deaktiviert und ruft `sudo /usr/local/sbin/translater-update` bei Bedarf auf.

* `translater-fetch` liest den Branch. `translater-build` erhält ein Git-Archiv ohne SSH-Schlüssel. Der Build führt Go-Tests, `go vet`, die PCM-Tests mit Node und den Linux-Build aus. Der laufende Dienst verwendet das Konto `translater`.
* Während aktiver WebSocket-Gespräche wartet der Wechsel bis zum nächsten Prüflauf. Beginnt ein Gespräch während des Builds, bleibt die fertige Version bis dahin liegen. Beim eigentlichen Wechsel sind für einige Sekunden keine neuen Verbindungen möglich. Ein neuer Versuch mit „Start“ genügt.
* Vor dem Wechsel sichert das Skript die bestehende SQLite-Datenbank nach `/var/backups/translater/`. Es behält nach erfolgreichem Wechsel sieben lokale Sicherungen sowie die aktuelle und vorherige Programmversion. **Die Datenbank und die zugehörige Datei `/var/lib/translater/vault.key` zusätzlich getrennt, geschützt und außerhalb des VPS sichern.** Der Schlüssel entsteht beim ersten Speichern eines API-Zugangs.
* Automatisch erneuert werden das Go-Programm und die eingebetteten Dateien in `web/`. Caddy, systemd, der Updater selbst, `/etc/translater/`, Modelle und der separate Python-Trenndienst bleiben unter manueller Kontrolle. Änderungen daran separat prüfen und installieren. Kein Skript aus dem abgerufenen Branch wird als root ausgeführt.
* Für die lokale Prüfung des Updaters im Projektordner `py -B -m unittest discover -s deploy -v` oder unter Linux `python3 -B -m unittest discover -s deploy -v` ausführen. Der Test verwendet nur lokale Beispieldaten.

## Fehler prüfen und zurückgehen

```sh
sudo journalctl -u translater-update.service -n 40 --no-pager
sudo journalctl -u translater.service -n 20 --no-pager
readlink /usr/local/bin/translater
sudo systemctl start translater-update.service
```

Der letzte Pfadteil der aktiven Programmdatei ist die Git-Commit-ID. Bei GitHub-Fehlern den Repo-Namen, Branch und die Domain in `/etc/translater/update.conf` sowie den Deploy Key prüfen. Bei Build-Fehlern die zuletzt angezeigte Prüfung lokal wiederholen. Die Ausgabe des fremden Codes wird im Update-Log unterdrückt. Für die automatischen Prüfungen bleiben Port, `DB_PATH`, Dienstname und `STREAM_LOCK_FILE` wie im Setup vorgegeben.

Bei einem fehlgeschlagenen Build läuft die alte Version weiter. Scheitert der Start oder die lokale Datenbankprüfung unter `/healthz`, versucht das Skript die vorherige Programmversion neu zu starten. Beim allerersten Start gibt es noch keine Vorgängerversion. Ein fehlgeschlagener Commit bleibt bis zu einer neuen Version oder einem bewussten erneuten Versuch gesperrt.

| Aktion auf dem VPS | Befehl |
| --- | --- |
| Automatische Prüfungen pausieren | `sudo systemctl disable --now translater-update.timer` |
| Vorgängerversion ohne Netzwerk aktivieren | `sudo /usr/local/sbin/translater-update --rollback` |
| Aktuellen Stand von GitHub erneut bauen | `sudo /usr/local/sbin/translater-update --retry` |
| Prüfungen fortsetzen | `sudo systemctl enable --now translater-update.timer` |

Vor dem manuellen Rollback ein laufendes Update und alle Gespräche abwarten. Die zurückgenommene Version bleibt gesperrt. Der Rollback wechselt nur das Programm. Datenbankänderungen müssen mit der Vorgängerversion kompatibel bleiben. Bei inkompatiblen Migrationen den Timer pausieren und die Wiederherstellung aus einer geprüften Sicherung gesondert planen. Ein funktionierender lokaler Healthcheck bestätigt weder HTTPS noch die Cloud-Dienste oder die Übersetzungsqualität.
