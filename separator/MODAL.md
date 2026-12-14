# Optionaler GPU-Test mit Modal GPU ab v0.5.5

Zweiklang bleibt auf Ubuntu. Caddy, Login, SQLite, Einladungen, Mikrofonwahl, Deepgram EU und Google EU bleiben am VPS. Nur ein angemeldeter Admin im Modus **Live** kann pro Gespräch die experimentelle Trennung auf Modal zuschalten. Der normale Tisch, die Demo und der Mikrofontest benötigen keinen Modal-Zugang. Der lokale Trenndienst und der Modus `table` sind für Modal überflüssig.

## Lokal ohne Cloudkonto testen

Ab v0.5.2 kann der Go-Client mit dem echten Python-WebSocket-Handler auf 127.0.0.1 sprechen. Der Test startet einen temporären Server mit simulierten Modellausgaben und beendet ihn anschließend. Kein Mikrofon, kein Abruf von Modellen, keine Zugangsdaten, keine externen KI-Dienste. In einer Python-3.12-Testumgebung in einem Quellcode-Checkout für Entwicklungstests ausführen.

```bash
python -m pip install numpy==1.26.4 scipy==1.13.1 uvicorn==0.47.0 websockets==16.0
T4_LOOPBACK=1 go test -count=1 -run '^TestT4' -v .
```

Der Test prüft zehn synthetische Messblöcke und die Verarbeitung mit 16, 44,1 und 48 kHz. Die simulierten Modelle erzeugen drei Töne und wechseln die Reihenfolge ihrer Ausgänge. Der Test erwartet drei stabile Spuren und einen stillen vierten Kanal. Er misst keine reale GPU-Geschwindigkeit oder Stimmtrennqualität. Die GitHub-Tests nutzen denselben lokalen Ablauf.

## Monatliches Testbudget

* In Modal unter **Usage & Billing** das [Workspace-Budget](https://modal.com/docs/guide/budgets) auf höchstens das tatsächlich verfügbare Guthaben begrenzen. Bei 30 USD verfügbarem Guthaben beispielsweise 30 USD Gesamtverbrauch und, sofern einstellbar, 0 USD zusätzliche Ausgaben. Die Verbrauchsgrenze gilt vor Anrechnung der Credits. Das Spend Limit begrenzt die eigenen Ausgaben danach. Auch andere Jobs im Workspace verbrauchen Guthaben.
* Ab v0.5.2 begrenzt `MODAL_MONTHLY_MINUTES` die GPU-Gesprächszeit aller Konten auf diesem Server gemeinsam. Voreinstellung 1.800 Minuten pro UTC-Kalendermonat. Der Wert 0 oder eine ungültige Zahl sperrt neue GPU-Gespräche. Nach Änderungen den Go-Dienst außerhalb eines Gesprächs neu starten. Die Anzeige unter **Admin → API-Zugänge** und bei aktiver GPU-Konfiguration unter **Nutzung** zeigt die in SQLite reservierten Fünf-Sekunden-Blöcke einschließlich Verbindungsaufbau. Das Zurücksetzen des Tageslimits verändert diesen Zähler nicht. Der normale Tisch bleibt ohne GPU nutzbar.
* Die lokale Zeitgrenze ist kein Kostendeckel. Der Abrechnungszeitraum bei Modal kann abweichen. Modellvorbereitung, `check-modal`, Container-Nachlauf, Netz, Speicher und andere Jobs werden vom lokalen Zähler nicht erfasst. Auch Deepgram und Google separat begrenzen.

## Vor dem Test

* Auf [Modal](https://modal.com/) einen eigenen privaten Workspace für Zweiklang anlegen. Unter [Pricing](https://modal.com/pricing) Kontingent, GPU, Prozessor, RAM und Netz prüfen. [Region selection](https://modal.com/docs/guide/region-selection) beschreibt die Zuschläge. Ein Container maximal, kein dauerhaft warmer Container. Start, Leerlauf bis zum Herunterfahren und wiederholte Tests können Kosten verursachen. Die Admin-Kostenschätzung berücksichtigt Modal nicht. Vier Deepgram-Kanäle können erheblich mehr kosten als ein normaler Tisch.
* Auf [Hugging Face](https://huggingface.co/pyannote/separation-ami-1.0) Modellbedingungen prüfen und bei Zustimmung den Zugang aktivieren. Einen [Lesetoken](https://huggingface.co/settings/tokens) für den Download erstellen. In Modal unter **Secrets** ein Secret namens `zweiklang-download` mit dem Feld `HF_READ_TOKEN` anlegen. Nur der CPU-Downloadjob erhält dieses Secret. Keine Schlüssel per Chat, Git, Shellargument oder Screenshot teilen.
* Die Funktion fordert genau eine GPU mit `region="eu"` (EWR) und `routing_region="eu-west"` (Dublin) an. Modal versucht [GPU-Alternativen](https://modal.com/docs/guide/gpu#gpu-fallbacks) ab T4, L4 und A10 bis hin zu B300. **Auch teure Karten sind möglich.** Die Region bleibt fest. Verfügbarkeit ist nicht garantiert. Der App-Name `zweiklang-t4` bleibt erhalten. Bei einem Upgrade von v0.5.4 einmal `setup-modal` ohne `--connect-only` ausführen. Die Prüfung zeigt das aktuelle Modell, spätere Gespräche können eine andere Karte erhalten. Als Admin während des Gesprächs die Nutzungsseite neu laden, um die aktive GPU zu sehen. Der Proxy akzeptiert ausschließlich authentifizierte WSS-Verbindungen vom Go-Client mit gültigem [Proxy Token](https://modal.com/docs/guide/webhook-proxy-auth). Wer dieses Token besitzt, kann ebenfalls Anfragen auslösen. Token getrennt von persönlichen Modal-Zugängen halten.
* Die Regionswahl gilt für Rechenleistung und Routing. Laut [Modal Data Residency](https://modal.com/docs/guide/data-residency) können Secrets, Images, Volumes und Plattformdaten in den USA liegen. Das Volume ist nur für Modelle. Die Anwendung hält Ton und Kurzzeitmerkmale nur im Arbeitsspeicher der Verbindung. Keine Gesprächsinhalte in Logs, Dateien oder Modal-Funktionsargumenten. Keinen ausschließlich deutschen oder EU-weiten Betrieb aller Plattformdaten annehmen. Vor echten Aufnahmen die Datenverarbeitung und Einwilligung aller Beteiligten klären.

## Einrichtung auf dem Ubuntu-VPS ab v0.5.3

Der Zweiklang-Updater liefert den Assistenten und die vier Dateien für Modal in der Go-Binärdatei mit. Voraussetzung ist die bestehende Ubuntu-Installation mit systemd-Updater, aktivem Dienst, eingerichtetem Modal-Workspace, freigeschaltetem Modell und dem Secret `zweiklang-download`. Die GPU bleibt bei einem normalen GitHub-Update ausgeschaltet, sofern sie vorher ausgeschaltet war.

In der interaktiven Root-SSH-Sitzung ausführen, wenn kein Gespräch läuft.

```bash
apt-get update && apt-get install -y python3-venv
/usr/local/bin/translater setup-modal
```

1. Vor dem Bestätigen das Modal-Budget prüfen. Mit `ja` startet die Einrichtung in einem temporären systemd-Dienst unter einem eigenen Benutzer. Die GPU läuft bei Modal. Auf dem VPS entsteht nur eine temporäre Python-Umgebung mit der Modal-CLI.
2. Den im SSH-Terminal angezeigten Anmeldelink im Browser öffnen und im richtigen Workspace bestätigen. Link vertraulich halten. Die CLI fordert ein auf eine Stunde begrenztes Zugangstoken an. Die lokale CLI-Konfiguration wird nach dem Deployment entfernt.
3. Der Assistent lädt auf Modal die Modelle in das private Volume und stellt die Funktion `separate` der App `zweiklang-t4` bereit. Die Modellgewichte dürfen nicht veröffentlicht werden. Die HTTPS-Adresse der Funktion aus der Ausgabe kopieren und beim Assistenten einfügen. Sie endet auf `.modal.run`.
4. In den Settings von Modal einen [Proxy Token](https://modal.com/docs/guide/webhook-proxy-auth) für die gleiche Umgebung anlegen. Die Token-ID und das zugehörige Secret einzeln verdeckt in die SSH-Eingabe einfügen. Die Go-App benötigt nur diese Proxy-Zugangsdaten. Das Hugging-Face-Secret dient allein dem Download.
5. Mit `ja` die kostenpflichtige GPU-Prüfung mit künstlichen Signalen starten. Sie verwendet weder Gesprächsdaten noch Google oder Deepgram. Der Assistent blockiert neue Gespräche während der Prüfung. Bereits aktive Gespräche verhindern den Test. Der Prüfaufruf öffnet die GPU auch bei bisher deaktivierter GPU-Option.
6. Erst nach bestandener Prüfung mit `ja` die lokale Freischaltung bestätigen. Der Assistent ersetzt die Modal-Einstellungen in `/etc/translater/translater.env` atomar und erhält das vorhandene Minutenlimit. Bei fehlendem Limit setzt er 1.800 Minuten. Er startet den Dienst nur außerhalb laufender Gespräche und Updates neu. Bei einem fehlgeschlagenen Gesundheitscheck versucht er die vorherige Konfiguration wiederherzustellen. Ein Abbruch hebt bereits erstellte Modal-Ressourcen nicht auf.
7. Nach HTTP 204 unter **Admin → Betrieb** den Modus **Live** wählen. Seite neu laden und als Admin **Stimmen trennen** pro Gespräch einschalten. Ab v0.8.0 für den direkten GPU-Test **Immer Modal** wählen. Die automatische Gerätewahl ist in der [Hauptanleitung](../README.md) beschrieben. Im gemeinsamen Tisch geht nur das automatisch gewählte Mikrofonsignal an Modal. Die GPU kann nur darin hörbare Stimmen trennen.

### Erneut verbinden oder testen

Die regionale Adresse vollständig übernehmen, z. B. `https://mein-workspace--zweiklang-t4-separate.eu-west.modal.run`. Den Teil `.eu-west` beibehalten. Die App ergänzt den Pfad `/separate` selbst.

Wenn die Funktion schon bereitsteht, bei einer unterbrochenen Verbindung oder zum Wechseln der Proxy-Zugangsdaten ohne erneuten Modelldownload ausführen.

```bash
/usr/local/bin/translater setup-modal --connect-only
```

Die Prüfung misst den Verbindungsaufbau separat. Anschließend simuliert sie zehn 800-ms-Blöcke mit 48 kHz über das Netzwerk. Die GPU trennt je ein synthetisches Rauschfenster und berechnet drei Stimmmerkmale. Zurück kommen vier stumme Kanäle. Der neunte sortierte Messwert muss unter 800 ms liegen. Diese Vorprüfung berücksichtigt weder reale Sprecherdynamik noch Transkription oder Übersetzung. Bei Fehlern vor der Freischaltung bleiben die bisherigen lokalen Zugangsdaten unverändert. Bei einem bereits aktiven GPU-Zugang vor einem erneuten Deployment auch laufende Gespräche beachten.

## Betrieb und Rückkehr

Die Verbindung transportiert pro Schritt einen 800-ms-Block PCM16 zum Modell und vier Spuren mit 16 kHz zurück. Der Container hält pro WebSocket ein eigenes Fünf-Sekunden-Fenster und temporäre Stimmmerkmale. Es wird maximal ein GPU-Gespräch gleichzeitig bedient. Bei Fehler, Timeout oder Stopp endet die Verarbeitung ohne Weitergabe der Originalmischung an Deepgram. Der erste Start kann durch das Laden der Modelle länger dauern. Erst nach der Fertigmeldung sprechen. Die Laufzeit einschließlich Aufbau zählt zum Tageslimit.

Für die Abnahme den [Test mit überlappenden Stimmen](README.md#test-am-tisch) durchführen. Zusätzlich eine zweistündige Verbindung und die Abschaltung nach Verlassen testen. Die lokale Prüfung verwendet Fakes. Reale Modellqualität, Laufzeit auf der GPU, Modal-Netzweg und Safari-Verhalten sind offen.

Zum Abschalten das Häkchen entfernen. Für die vollständige Sperre `MODAL_ENABLE=0` setzen und den Go-Dienst außerhalb eines Gesprächs neu starten. In Modal den Proxy Token widerrufen und die App stoppen, wenn sie nicht mehr benötigt wird. Gespeicherte Modelle und Zugangsdaten bei Bedarf separat entfernen. Der GitHub-Updater aktualisiert die Go-App. Änderungen am GPU-Code erfordern einen erneuten Aufruf von `/usr/local/bin/translater setup-modal` auf dem VPS.

Lokale Tests ohne Modal-Konto mit NumPy und SciPy im Repo ausführen.

```sh
python -B -m unittest discover -s separator -v
go test ./...
go vet ./...
```
