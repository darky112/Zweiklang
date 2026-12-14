# Optionaler GPU-Test mit Modal T4 ab v0.5.1

Zweiklang bleibt auf Ubuntu. Caddy, Login, SQLite, Einladungen, Mikrofonwahl, Deepgram EU und Google EU bleiben am VPS. Nur ein angemeldeter Admin im Modus **Live** kann pro Gespräch die experimentelle Trennung auf Modal zuschalten. Der normale Tisch, die Demo und der Mikrofontest benötigen keinen Modal-Zugang. Der lokale Trenndienst und der Modus `table` sind für Modal überflüssig.

## Lokal ohne Cloudkonto testen

Ab v0.5.2 kann der Go-Client mit dem echten Python-WebSocket-Handler auf 127.0.0.1 sprechen. Der Test startet einen temporären Server mit simulierten Modellausgaben und beendet ihn anschließend. Kein Mikrofon, kein Abruf von Modellen, keine Zugangsdaten, keine externen KI-Dienste. In einer Python-3.12-Testumgebung im Repo unter PowerShell ausführen.

```powershell
python -m pip install numpy==1.26.4 scipy==1.13.1 uvicorn==0.47.0 websockets==16.0
$env:T4_LOOPBACK = "1"
go test -count=1 -run '^TestT4' -v .
```

Der Test prüft zehn synthetische Messblöcke und die Verarbeitung mit 16, 44,1 und 48 kHz. Die simulierten Modelle erzeugen drei Töne und wechseln die Reihenfolge ihrer Ausgänge. Der Test erwartet drei stabile Spuren und einen stillen vierten Kanal. Er misst keine reale GPU-Geschwindigkeit oder Stimmtrennqualität. Die GitHub-Tests nutzen denselben lokalen Ablauf.

## Monatliches Testbudget

* In Modal unter **Usage & Billing** das [Workspace-Budget](https://modal.com/docs/guide/budgets) auf höchstens das tatsächlich verfügbare Guthaben begrenzen. Bei 30 USD verfügbarem Guthaben beispielsweise 30 USD Gesamtverbrauch und, sofern einstellbar, 0 USD zusätzliche Ausgaben. Die Verbrauchsgrenze gilt vor Anrechnung der Credits. Der Spend Limit begrenzt die eigenen Ausgaben danach. Auch andere Jobs im Workspace verbrauchen Guthaben.
* Ab v0.5.2 begrenzt `MODAL_MONTHLY_MINUTES` die GPU-Gesprächszeit aller Konten auf diesem Server gemeinsam. Voreinstellung 1.800 Minuten pro UTC-Kalendermonat. Der Wert 0 oder eine ungültige Zahl sperrt neue GPU-Gespräche. Nach Änderungen den Go-Dienst außerhalb eines Gesprächs neu starten. Die Anzeige unter **Admin → API-Zugänge** und bei aktiver GPU-Konfiguration unter **Nutzung** zeigt die in SQLite reservierten Fünf-Sekunden-Blöcke einschließlich Verbindungsaufbau. Das Zurücksetzen des Tageslimits verändert diesen Zähler nicht. Der normale Tisch bleibt ohne GPU nutzbar.
* Die lokale Zeitgrenze ist kein Kostendeckel. Der Abrechnungszeitraum bei Modal kann abweichen. Modellvorbereitung, `check-modal`, Container-Nachlauf, Netz, Speicher und andere Jobs werden vom lokalen Zähler nicht erfasst. Auch Deepgram und Google separat begrenzen.

## Vor dem Test

* Auf [Modal](https://modal.com/) einen eigenen privaten Workspace für Zweiklang anlegen. Unter [Pricing](https://modal.com/pricing) Kontingent, GPU, Prozessor, RAM und Netz prüfen. [Region selection](https://modal.com/docs/guide/region-selection) beschreibt die Zuschläge. Ein Container maximal, kein dauerhaft warmer Container. Start, Leerlauf bis zum Herunterfahren und wiederholte Tests können Kosten verursachen. Die Admin-Kostenschätzung berücksichtigt Modal nicht. Vier Deepgram-Kanäle können erheblich mehr kosten als ein normaler Tisch.
* Auf [Hugging Face](https://huggingface.co/pyannote/separation-ami-1.0) Modellbedingungen prüfen und bei Zustimmung den Zugang aktivieren. Einen [Lesetoken](https://huggingface.co/settings/tokens) für den Download erstellen. In Modal unter **Secrets** ein Secret namens `zweiklang-download` mit dem Feld `HF_READ_TOKEN` anlegen. Nur der CPU-Downloadjob erhält dieses Secret. Keine Schlüssel per Chat, Git, Shellargument oder Screenshot teilen.
* Die Funktion fordert genau eine T4 mit `region="eu"` (EWR) und `routing_region="eu-west"` (Dublin) an. Keine Ersatzregion, keine Ersatz-GPU. Der Proxy akzeptiert ausschließlich authentifizierte WSS-Verbindungen vom Go-Client mit gültigem [Proxy Token](https://modal.com/docs/guide/webhook-proxy-auth). Wer dieses Token besitzt, kann ebenfalls Anfragen auslösen. Token getrennt von persönlichen Modal-Zugängen halten.
* Die Regionswahl gilt für Rechenleistung und Routing. Laut [Modal Data Residency](https://modal.com/docs/guide/data-residency) können Secrets, Images, Volumes und Plattformdaten in den USA liegen. Das Volume ist nur für Modelle. Die Anwendung hält Ton und Kurzzeitmerkmale nur im Arbeitsspeicher der Verbindung. Keine Gesprächsinhalte in Logs, Dateien oder Modal-Funktionsargumenten. Keinen ausschließlich deutschen oder EU-weiten Betrieb aller Plattformdaten annehmen. Vor echten Aufnahmen die Datenverarbeitung und Einwilligung aller Beteiligten klären.

## Vorbereitung am Windows-PC

Im aktualisierten Repo PowerShell öffnen. Die folgenden Modal-Befehle richten externe Ressourcen ein und können Kosten auslösen. Die CLI öffnet die Anmeldung im Browser. Das private Volume enthält zugangsbeschränkte Modellgewichte und darf nicht veröffentlicht werden.

```powershell
python -m venv .venv
.\.venv\Scripts\python.exe -m pip install modal==1.7.0
.\.venv\Scripts\python.exe -m modal setup
.\.venv\Scripts\python.exe -m modal run separator/modal_app.py::prepare
.\.venv\Scripts\python.exe -m modal deploy separator/modal_app.py
```

Der erste Lauf baut das Python-3.12-Image und lädt die Modelle. Bei Fehlern vor dem Deployment stoppen. Die CPU-Funktion benötigt den Lesetoken nur zum Vorbereiten. Danach kann der Lesetoken bei Hugging Face widerrufen werden. Für künftige Modellupdates einen neuen Lesetoken eintragen. Modal liefert beim Deployment eine URL mit einem Hostnamen auf `.modal.run`. Im selben Modal-Environment einen **Proxy Token** erstellen. Die normale CLI-Anmeldung wird auf dem VPS nicht benötigt.

## Auf dem VPS

Als root sicherstellen, dass die App mindestens v0.5.1 zeigt. Mit `nano /etc/translater/translater.env` die folgenden Zeilen ergänzen. Platzhalter im Editor ersetzen, alle übrigen Einstellungen beibehalten. Nur den Host der eigenen Funktion ohne Protokoll, Pfad oder Slash verwenden.

```ini
MODAL_ENABLE=0
MODAL_MONTHLY_MINUTES=1800
MODAL_HOST=DEIN-HOST.modal.run
MODAL_PROXY_KEY=TOKEN-ID
MODAL_PROXY_SECRET=TOKEN-SECRET
```

Der explizite Prüfaufruf öffnet auch bei ausgeschaltetem Webzugang eine GPU-Verbindung. Er verwendet kein Mikrofon, keine Datenbank und keine Deepgram- oder Google-Aufrufe.

```bash
chmod 600 /etc/translater/translater.env
systemd-run --pipe --wait --collect -p User=translater -p EnvironmentFile=/etc/translater/translater.env /usr/local/bin/translater check-modal
```

Der Test misst den Verbindungsaufbau separat. Anschließend simuliert er zehn 800-ms-Blöcke mit 48 kHz über das Netzwerk. Die T4 trennt je ein synthetisches Rauschfenster und berechnet drei Stimmmerkmale. Zurück kommen vier stumme Kanäle. Der neunte sortierte Messwert muss unter 800 ms liegen. Das ist eine Vorprüfung. Sie berücksichtigt weder reale Sprecherdynamik noch Transkription oder Übersetzung. Bei Abbruch, ausbleibender T4-Zuteilung oder zu hoher Latenz ausgeschaltet lassen. Zugang, Modellfreigabe und Containerstart prüfen.

Erst nach Erfolg in derselben Datei `MODAL_ENABLE=1` setzen und **außerhalb eines Gesprächs** `systemctl restart translater` ausführen. In **Admin → Betrieb** den Modus **Live** wählen. Die Anzeige unter **API-Zugänge** bestätigt nur die Konfiguration. Seite neu laden und auf der Startseite **Stimmen trennen · Modal T4** anhaken. Zuerst ein einzelnes Telefon, anschließend optional den gemeinsamen Tisch mit weiteren Geräten testen. Der QR-Code weist auch Gäste auf Modal hin. Beim gemeinsamen Tisch geht nur das automatisch gewählte Mikrofonsignal an Modal. Die T4 kann nur Stimmen trennen, die darin hörbar sind.

## Betrieb und Rückkehr

Die Verbindung transportiert pro Schritt einen 800-ms-Block PCM16 zum Modell und vier Spuren mit 16 kHz zurück. Der Container hält pro WebSocket ein eigenes Fünf-Sekunden-Fenster und temporäre Stimmmerkmale. Es wird maximal ein GPU-Gespräch gleichzeitig bedient. Bei Fehler, Timeout oder Stopp endet die Verarbeitung ohne Weitergabe der Originalmischung an Deepgram. Der erste Start kann durch das Laden der Modelle länger dauern. Erst nach der Fertigmeldung sprechen. Die Laufzeit einschließlich Aufbau zählt zum Tageslimit.

Für die Abnahme den [Test mit überlappenden Stimmen](README.md#test-am-tisch) durchführen. Zusätzlich eine zweistündige Verbindung und die Abschaltung nach Verlassen testen. Die lokale Prüfung verwendet Fakes. Reale Modellqualität, Laufzeit auf der T4, Modal-Netzweg und Safari-Verhalten sind offen.

Zum Abschalten das Häkchen entfernen. Für die vollständige Sperre `MODAL_ENABLE=0` setzen und den Go-Dienst außerhalb eines Gesprächs neu starten. In Modal den Proxy Token widerrufen und die App stoppen, wenn sie nicht mehr benötigt wird. Gespeicherte Modelle und Zugangsdaten bei Bedarf separat entfernen. Der GitHub-Updater aktualisiert die Go-App. Änderungen am GPU-Code erfordern ein separates `modal deploy` vom PC.

Lokale Tests ohne Modal-Konto mit NumPy und SciPy im Repo ausführen.

```sh
python -B -m unittest discover -s separator -v
go test ./...
go vet ./...
```
