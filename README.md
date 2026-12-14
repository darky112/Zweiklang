# Zweiklang · Live-Dolmetscher

Eine mobile Webseite für drei bis vier Personen an einem Tisch mit einem oder mehreren Telefonen. Der Go-Prozess liefert HTML, CSS, JS und AudioWorklet aus und verbindet sich im Live-Betrieb mit zwei externen KI-Diensten. Nur **Deutsch ↔ Russisch** ist freigeschaltet. Für den ersten Test ist kein Cloudkonto erforderlich.

**Für den kleinen VPS** in der Administration unter **Betrieb → Live** wählen. Einzelgerät und gemeinsamer Tisch brauchen jeweils nur einen Audiokanal und keine lokale KI. Für mehrere Telefone auf der Startseite **Gemeinsamer Tisch** aktivieren. Der experimentelle Modus `MODE=table` ist ein separates Projekt zur [lokalen Trennung einer einzelnen Aufnahme](separator/README.md) und benötigt deutlich mehr Rechenleistung.

Der [lokale GPU-Integrationstest](separator/MODAL.md#lokal-ohne-cloudkonto-testen) prüft den Datenweg zwischen Go und Python ohne Modal-Konto. Die App begrenzt GPU-Gespräche ab v0.5.2 standardmäßig auf 30 Stunden im UTC-Kalendermonat. Das Kostenlimit wird separat bei Modal eingerichtet.

Der [Ubuntu-Assistent für Modal](separator/MODAL.md#einrichtung-auf-dem-ubuntu-vps-ab-v053) ist ab v0.5.3 im Server enthalten. Der Befehl `/usr/local/bin/translater setup-modal` läuft direkt in der Root-SSH-Sitzung.

Für den optionalen [Test der Stimmtrennung auf einer Modal GPU](separator/MODAL.md) ab v0.5.1 bleibt Ubuntu der Hauptserver. Nur die Modellrechnung läuft extern. Der Test ist standardmäßig deaktiviert und erfordert eine separate Freischaltung. Vor einem echten Gespräch die zusätzliche Verarbeitung mit allen Beteiligten klären.

Ab v0.8.1 bricht Zweiklang bei Stopp oder Verbindungsverlust auch einen noch laufenden WebSocket-Verbindungsaufbau zu Modal oder Deepgram ab. Beim automatischen Wechsel zu Modal verwirft der VPS eine verspätete Antwort des Hauptgeräts. Bereits gestartete Cloud-Ressourcen können beim Anbieter noch Kosten verursachen.

## Automatische Gerätewahl ab v0.8.0

Als Admin im Live-Modus mit konfiguriertem Modal-Zugang **Stimmen trennen** aktivieren. Vor dem Start alle Beteiligten über die Übertragung an VPS, Hauptgerät und gegebenenfalls Modal im EWR sowie Deepgram und Google informieren. Ohne aktivierte Trennung startet weder ein Gerätetest noch Modal.

* **Automatisch · Gerät zuerst** prüft beim Start das Hauptgerät unabhängig von Betriebssystem und Hersteller. Ein Web Worker rechnet mit drei synthetischen harmonischen Signalen auf der CPU und, falls verfügbar, mit WebGPU für die Tonhöhensuche. Nach dem Aufwärmen müssen in sechs Durchläufen die drei Grundtöne auf verschiedenen Spuren dominieren. Die App wählt den Rechenweg mit der kürzeren maximalen Blockzeit. Über 320 ms für 800 ms Audio, bei fehlendem Worker, fehlerhafter Ausgabe oder nach 6,5 s ohne Ergebnis startet direkt Modal. Der Test sendet keine Mikrofonaufnahmen an Modal.
* **Immer Modal** nutzt direkt das bestehende KI-Modell. Die lokale Variante nutzt experimentelle Signalverarbeitung anhand von Tonhöhen und Obertönen. Ähnliche Tonlagen, Hintergrundmusik, stimmlose Laute und schnelle Tonhöhenwechsel können zu Vermischungen oder wechselnden Spuren führen. Die angezeigten Buchstaben bezeichnen Spuren, keine bestätigten Personen. Ein schneller Test belegt keine Erkennungsqualität.
* Der VPS erhält weiterhin den Ton und wählt am Tisch das Mikrofon aus. Bei Geräteverarbeitung sendet er den ausgewählten Monoton mit 16 kHz an den Browser des Gastgebers, der vier Spuren zurückliefert. Auch das Mikrofon eines Gastes kann dabei am Hauptgerät verarbeitet werden. Diese Runde kostet zusätzlich ca. 32 kB/s Download und 128 kB/s Upload am Hauptgerät. Die Zeitachse enthält wie bei Modal 400 ms Vorlauf. Deepgram verarbeitet in beiden Varianten vier Kanäle. Der Betrieb ist nicht offline.
* Wenn die Antwort einschließlich Netzweg länger als 650 ms braucht oder der Worker ausfällt, versucht der VPS einmalig auf Modal zu wechseln. Er prüft Adminrechte, Sitzung, freie GPU-Verbindung und Monatslimit erneut. Ab dem Wechsel zählt das Modal-Limit. Bei gesperrtem Zugang, belegter GPU oder fehlendem Kontingent endet das Gespräch mit einer Meldung. Während des Kaltstarts bleibt die Spracherkennung mit Stille verbunden. Mikrofone senden weiter an den VPS, doch in der Lücke gesprochene Wörter gehen verloren. Erst nach der Live-Anzeige weitersprechen. Spurzuordnungen können sich ändern. Eine unterbrochene Internetverbindung beendet die Sitzung.
* Der Vergleichstest prüft das Gerät bei jedem Durchgang erneut. Für einen direkten Filtervergleich nur Ergebnisse mit demselben Rechenweg vergleichen oder **Immer Modal** verwenden. Bei beiden Durchgängen können Gebühren entstehen.

### Geräteabnahme

Auf iPhone/Safari, Android/Chrome und Notebook jeweils WLAN und, wo möglich, Mobilfunk prüfen. Gerät, Browser, angezeigten Rechenweg und maximale Blockzeit notieren. Nach einem längeren Gespräch mit zwei und drei überlappenden Stimmen Spurwechsel, fehlende Wörter, Latenz, Erwärmung und Akkuverbrauch vergleichen. **Immer Modal** als Referenz nutzen. Auch Stopp während der Prüfung, Hintergrundbetrieb und einen Wechsel zu Modal testen. Lokale automatische Tests verwenden künstliche Signale und simulierte Cloud-Verbindungen.

## Rauschunterdrückung ab v0.7.0

Vor dem Start auf dem Hauptgerät auswählen. Die Einladung übernimmt die Einstellung für Gastmikrofone. In der Demo erscheinen die lokalen Optionen erst mit aktiviertem Mikrofontest.

| Modus | Wirkung |
|---|---|
| Aus | Fordert beim Browser die Abschaltung der Rauschunterdrückung an. Keine zusätzliche Filterung durch Zweiklang. |
| Standard | Fordert den Browserfilter an. Wenn das Gerät ihn nicht bestätigt, dämpft ein Hochpass bei 85 Hz tiefe Störgeräusche. |
| Adaptiv · Trennung | Nur für Admins im Live-Modus mit konfigurierter Modal-GPU. Aktiviert die kostenpflichtige Stimmtrennung mit vier Kanälen. Fordert die Abschaltung des Browserfilters an. |

Die Anzeige nennt die vom Browser bestätigte Einstellung, sofern verfügbar. Manche Geräte können die Anforderung ignorieren. Die Hinweise zu leisen Signalen und möglicher Übersteuerung bewerten den Pegel am jeweiligen Gerät vor der Übertragung. Auch leises Hintergrundrauschen kann einen Hinweis auslösen.

Für den adaptiven Filter nutzt der VPS die getrennten Spuren vom Gerät oder von Modal. Er misst die Energie des Mikrofons in vier Frequenzbändern und gleicht die 400 ms Vorlauf des Modells aus. Wenn alle vier Spuren still sind, aktualisiert er den geschätzten Rauschpegel. Nach mindestens fünf solchen 20-ms-Fenstern dämpft er leise Bandanteile pro Sprachspur vor Deepgram. Bei durchgehender Sprache fehlen eventuell Messfenster. Leise Wörter können verloren gehen. Die Filterung benötigt kein neues Modal-Deployment. **Admin → Betrieb → Adaptive Rauschunterdrückung** bietet Sanft, Ausgewogen (Vorgabe) und Stark. Die Einstellung gilt für neue Gespräche mit adaptivem Filter.

### Vergleich mit demselben Testsatz

1. Im Live-Modus am Einzelgerät Standard oder Adaptiv wählen und **Filter vergleichen** aktivieren. Vorher Einverständnis und Budget prüfen. Beide Durchgänge nutzen die gewählten externen Dienste. Mit „Immer Modal“ läuft die GPU in beiden Durchgängen.
2. **A ohne Filter starten**, auf Live warten, zwei Sekunden Raumgeräusch zulassen, den angezeigten deutschen Satz einmal vorlesen. Übersetzung abwarten, dann stoppen.
3. **B mit Filter starten** und mit derselben Stimme, Entfernung und Geräuschquelle wiederholen. Keine weiteren Sprecher während des Vergleichs. Bei ganz ausgebliebener Erkennung den Durchgang wiederholen.
4. Die App vergleicht den erkannten Originaltext lokal mit dem Testsatz. Großschreibung und Satzzeichen bleiben unberücksichtigt. Wortänderungen, Auslassungen und Einfügungen senken die Übereinstimmung. 100 % bedeutet identische Wortfolge. Die Zahl misst weder Übersetzungsqualität noch die Genauigkeit in einer Diskussion. Mehrmals mit verschiedenen Abständen und leisen Stimmen testen. Bei identischen Browser-Einstellungen die Angaben zur tatsächlich aktiven Filterung beachten.
5. Am iPhone in Safari über WLAN und Mobilfunk kontrollieren, dass Stopp den Mikrofonzugriff beendet, dass am gemeinsamen Tisch die Gastgeräte denselben Modus anfordern und dass der reine Mikrofontest keine GPU startet. Für Warnungen mit normaler Stimme den Abstand variieren. Keine absichtlich lauten Geräusche erzeugen.

## Gemeinsamer Tisch ab Version 0.5.0

1. Nur der Gastgeber meldet sich an. Einverständnis aller Anwesenden einholen. Darauf hinweisen, dass freigegebene Mikrofone beim Tabwechsel oder Sperren des Geräts weiter senden können. Am iPhone die HTTPS-Adresse verwenden. Lokal können getrennte Browserfenster am selben Computer über localhost testen.
2. **Gemeinsamer Tisch** wählen, Namen eintragen und zunächst **Nur Mikrofone testen** aktivieren. Bis zu drei Minuten laufen die Geräteauswahl und die Pegelanzeige auf dem eigenen Server. Es gibt keine Cloud-Aufrufe und keine Übersetzungen. Die Verbindungszeit zählt zum Tageslimit des Gastgebers.
3. Gäste scannen den QR-Code mit der Systemkamera. Die App hat keinen Kamerazugriff. Namen angeben und Mitlesen mit oder ohne eigenes Mikrofon wählen. Jedes Mikrofon braucht einmalig die Erlaubnis. Vor der Freigabe fließt vom Gast kein Audio an den Server. Der Gastgeber tippt die vier Ziffern vom sichtbaren Gastgerät ein und wählt **Zulassen**. Freigabe nur im direkten Sichtkontakt. Der Code verhindert keinen absichtlichen Fernbeitritt mit weitergegebenem Code.
4. Die Einladung im URL-Fragment wechselt jede Minute. Die Anfrage bleibt bis zu zwei Minuten gültig. Bis zu acht Geräte einschließlich Gastgeber und acht offene Anfragen. **Tisch sperren** weist wartende Gäste ab und sperrt neue Beitritte. Freigegebene Geräte bleiben verbunden. Wieder öffnen erzeugt eine neue Einladung. Namen sind selbst gewählt. Die grüne Markierung bezeichnet das Mikrofon, keine identifizierte Person.
5. Die Prozentzahl gibt den Anteil verfügbarer 20-ms-Blöcke im letzten halben Sekundenfenster an. Sie misst weder die Erkennungsqualität noch die Internetgeschwindigkeit. Zum Test nacheinander an den verschiedenen Plätzen sprechen, das ausgewählte Mikrofon stummschalten und den Wechsel kontrollieren. **Stumm** betrifft nur dieses Gerät. Andere Mikrofone können die Person weiterhin hören.
6. **Tisch beenden**, Testhäkchen entfernen und **Tisch öffnen**. Für den neuen Tisch erneut scannen und freigeben. Demo liefert feste Beispielsätze. Im Live-Betrieb gehen nur der ausgewählte Monokanal an Deepgram und stabile Textabschnitte an Google. Alle Geräte sehen denselben Verlauf ab ihrer Freigabe. Nur der Gastgeber korrigiert die Sprache. Auf jedem Gerät kann man unabhängig beide Sprachen oder nur die gewählte Sprache anzeigen. Die Auswahl folgt der Liste der freigegebenen Sprachpaare. Gäste verlieren beim Verlassen den sichtbaren Verlauf. Ein reiner Tabwechsel beendet den Tisch nicht. Unterbricht das Gerät des Gastgebers die Aufnahme oder Verbindung, endet der Tisch.

Alle sendenden Geräte liefern PCM16 an den VPS (bei 48 kHz je rund 96 kB/s zuzüglich Transport). Go gleicht kurze Schwankungen mit einem kleinen Puffer aus, rechnet auf 16 kHz um und bewertet alle 20 ms Pegel und Hintergrundgeräusch. Ein deutlich besseres Signal muss sich mehrere Blöcke halten. Bei Ausfall kann ein bereits gepuffertes Mikrofon sofort übernehmen. Ein Vergleich des Pegelverlaufs bremst den Wechsel auf verzögerte Kopien. Es gibt einen Erkennungsstream, eine Übersetzungswarteschlange und eine gemeinsame Verteilung der Ergebnisse. Gleiche IDs und identische, stark zeitlich überlappende Ergebnisse werden gefiltert. Echte Wiederholungen bleiben erhalten. Große Netzunterschiede, Echo und gleichzeitiges Sprechen können weiterhin zu Dopplungen oder Wortverlust führen. Es gibt keine zuverlässige Trennung überlappender Stimmen.

## In der lokalen Demo starten

Go ab 1.26.0 und ein Terminal genügen. Beim ersten Build lädt Go die Module aus `go.sum`. Im Repo ausführen, unter Windows mit PowerShell oder unter Linux.

```sh
go run . add-user tisch
go run . make-admin tisch
go run .
```

Ein eigenes Passwort mit mindestens zwölf Zeichen zweimal verdeckt eingeben. Es gibt kein mitgeliefertes Konto und keine Registrierung im Browser. Beide Aufrufe verwenden dieselbe Datei `translater.db` im Arbeitsverzeichnis. Für private Daten einen Speicherort außerhalb synchronisierter Ordner wählen und `DB_PATH` vor beiden Aufrufen setzen. Wenn `go run` im Terminal keine verdeckte Eingabe unterstützt, zuerst `go build -o translater .` ausführen (unter Windows `translater.exe`) und die Binärdatei direkt aufrufen.

1. Auf dem **gleichen Rechner** in aktuellem Chrome [http://localhost:8080](http://localhost:8080) öffnen. Die lokale Demo leitet den Aufruf von `http://127.0.0.1:8080/` automatisch auf diese Adresse weiter. Secure-Cookies bleiben auch lokal aktiviert. Diese HTTP-Ausnahme gilt in der Konfiguration nur für die lokale Demo. Für Safari auf dem iPhone die HTTPS-Adresse über Caddy verwenden.
2. Anmelden, Sprachen ggf. tauschen und **Live-Übersetzung starten** antippen. Ohne Häkchen läuft die Demo ohne Mikrofon. Das Häkchen „Mikrofon testen“ prüft Freigabe und PCM-Übertragung zum eigenen Go-Server. Er verwirft den Ton, die Sätze bleiben simuliert. Die Demo sendet nichts an KI-Anbieter.
3. Der erste Beispielsatz wird schrittweise sichtbar. Nach etwa fünf Sekunden erscheinen drei gleichzeitige, simulierte Stimmen A–C. Später fragt ein Beitrag nach der Sprache. Über **Deutsch** oder **Russisch** unter dem Beitrag die Sprache des Originals wählen. Die Demo kennt nur feste Satzpaare. Eine absichtlich falsche Zuordnung kann denselben Text als Ziel ergeben.
4. **Pause** beendet Mikrofon und Stream. **Fortsetzen** öffnet einen neuen Stream. **Stopp** gibt die Sprachwahl wieder frei. Bereits gelesene Beiträge bleiben im Tab. **Leeren** entfernt auf dem Hauptgerät auch gerade sichtbare vorläufige Texte. Verspätete Ergebnisse für diese Beiträge bleiben ausgeblendet. Die Anzeige anderer Geräte am Tisch bleibt unverändert. Korrekturen sind nur im laufenden Stream möglich. Ein neuer Demostream beginnt wieder beim ersten Satz.
5. Beim Abmelden wird die Sitzung widerrufen. Den Server mit Strg+C beenden.

## Administration

Nach der Anmeldung führt **Admin** neben der Überschrift zum [lokalen Adminbereich](http://localhost:8080/admin). Auf dem VPS gilt derselbe Pfad `/admin` unter der HTTPS-Adresse des Servers. Die Verwaltungsseiten benötigen kein JavaScript. Konten ohne Adminrechte erhalten keinen Zugriff, auch bei direktem Aufruf.

Für ein bestehendes Windows-Konto den bisherigen Prozess mit Strg+C beenden und im selben Projektordner einmalig die folgenden Befehle ausführen. `tisch` durch den eigenen Benutzernamen ersetzen. Beim ersten Start nach dem Update erweitert die App bestehende SQLite-Tabellen. Vor dem Update eine Sicherung der geschlossenen Datenbank anlegen.

```powershell
.\translater.exe make-admin tisch
.\translater.exe
```

`make-admin` ist ein lokaler Verwaltungsbefehl. Er schaltet das benannte Konto frei, erteilt Adminrechte und widerruft dessen bisherige Sitzungen. Anschließend erneut anmelden. Vorhandene Konten erhalten beim Update keine automatischen Adminrechte. Für einen vergessenen Zugang kann der Serverbetreiber lokal ein neues Konto anlegen, es per CLI zum Admin machen und das alte Passwort in der Verwaltung zurücksetzen.

| Bereich | Aufgaben |
|---|---|
| Übersicht | Betriebsmodus, verfügbare Konten, Sitzungen, Aufnahmen, Tagesverbrauch und Dienste prüfen |
| Benutzer | Anlegen, umbenennen, sperren, freigeben, löschen, Passwort setzen, Rollen und individuelle Tageslimits ändern. 0 übernimmt das Standardlimit. Das eigene Konto kann sich weder sperren noch löschen oder herabstufen. |
| Sitzungen | Einzelne Sitzungen widerrufen, aktive Tische mit Gästezahl prüfen oder laufende Aufnahmen sofort beenden. Im Benutzerbereich lässt sich ein Konto auf allen Geräten abmelden. |
| API-Zugänge | Deepgram-Schlüssel sowie Google-Projekt und Dienstkonto-JSON (bis 64 KiB) eintragen, ersetzen, testen oder deaktivieren. „Hinterlegt“ bestätigt die lokale Prüfung. Externe Tests laufen nur auf Knopfdruck, können Kosten verursachen und überprüfen keine echte Gesprächsqualität. |
| Betrieb | Demo, Live oder lokale Stimmtrennung wählen, Sprachreihenfolge und Minutenlimits setzen oder Wartungsmodus aktivieren. Wartung stoppt Aufnahmen und blockiert neue Starts. Die Anmeldung bleibt möglich. |
| Nutzung | Gesprächszeit pro Konto, die letzten sieben UTC-Tage und die letzten 20 Verwaltungsänderungen einsehen. Ab 0.5.0 Audio-Kanalsekunden und Unicode-Zeichen je Übersetzungsversuch mit eigenen Preisen im Browser schätzen. |

Für Rollenwechsel, Passwortänderungen, Löschen und Änderungen der API-Zugänge wird das eigene Admin-Passwort erneut verlangt. Sperren, Rollen- und Passwortwechsel beenden die betreffenden Sitzungen. Vor Wechsel von Betriebsmodus oder Zugangsdaten laufende Aufnahmen stoppen. Bereits geöffnete Seiten nach einem Betriebswechsel neu laden. Die WebSocket-Prüfung weist veraltete Modi zurück. Die Web-App sendet weder gespeicherte API-Schlüssel noch den privaten Google-Schlüssel an den Browser zurück.

Unter **Benutzer → Konto → Tageskontingent** kann ein Admin nach Stopp des Gesprächs und Passwortbestätigung das volle Tageslimit erneut freigeben. Die Statistik bleibt erhalten. Der Vorgang wird protokolliert. Das setzt keine externen Quoten zurück. Die zusätzliche SQLite-Tabelle `meters` wird automatisch angelegt, ohne alte Nutzungswerte zu ändern.

### Speicherorte und Vorrang

* Für die lokale Demo werden keine Dienstschlüssel benötigt. Echte Zugänge direkt auf der HTTPS-Seite des VPS eintragen. Im Adminbereich hinterlegte Zugangsdaten werden mit AES-256-GCM in SQLite verschlüsselt. Die Datei mit dem zufälligen 32-Byte-Schlüssel entsteht erst beim ersten Speichern. Der Pfad ist über `VAULT_KEY_FILE` konfigurierbar. Die systemd-Vorlage verwendet mit `.env.example` den Pfad `/var/lib/translater/vault.key`. Ohne Vorgabe nutzt Windows `%LOCALAPPDATA%\zweiklang\vault.key`, Linux das Benutzer-Konfigurationsverzeichnis unter `zweiklang/vault.key`.
* Datenbank und Schlüsseldatei getrennt und zugriffsgeschützt sichern. Ohne die passende Datei kann der Server verschlüsselte Zugänge nicht mehr lesen und bricht den Start ab. Die Verschlüsselung schützt eine isolierte Datenbankkopie. Wer den gesamten Server kontrolliert, kann auch auf die Datei zugreifen.
* Nach dem Speichern im Bereich Betrieb haben diese Einstellungen Vorrang vor `MODE`, `STREAM_MINUTES` und `DAILY_MINUTES`. Unter API-Zugänge übersteuert jeder Dienst einzeln die Servervorgabe. „Zugang deaktivieren“ löscht den gespeicherten Wert und blockiert einen Rückgriff auf Umgebungsvariablen. „Servervorgabe verwenden“ entfernt die Web-Einstellung und liest die Prozessumgebung. Zum vollständigen Widerruf beim Anbieter den ursprünglichen Schlüssel dort sperren. Änderungen an der systemd-Umgebungsdatei erfordern einen Dienstneustart.
* Betriebssystem, DNS, HTTPS, Datenbankpfad, Verschlüsselungsschlüssel und der einmalige Modelldownload bleiben auf dem Server. Die EU-Endpunkte sind fest eingebaut. Die Adminseite prüft für den Trenndienst nur, ob der Unix-Socket vorhanden ist.

## Ubuntu-VPS hinter Caddy

Für einen frischen Server mit privatem GitHub-Repo gibt es die [Einrichtung mit automatischen Updates und Rollback](deploy/README.md). Wer diesen Weg wählt, überspringt die manuelle Installation unten und macht nach dem Demo-Test bei [Zugänge für Tischmodus und Einzelmodus](#zugänge-für-tischmodus-und-einzelmodus) weiter.

Anleitung für einen eigenen Ubuntu-Server mit systemd, aktueller [Go-Installation](https://go.dev/doc/install) und [Caddy 2 aus dem offiziellen Paket](https://caddyserver.com/docs/install#debian-ubuntu-raspbian). DNS der eigenen Domain auf den VPS legen. TCP 80/443 für Caddy erreichbar machen. Port 8080 bleibt lokal. Kein Tunnel. Die Beispiele setzen eine Erstinstallation voraus.

### Bauen und Konto anlegen

```sh
go version
go test ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -o translater .
sudo useradd --system --user-group --home-dir /var/lib/translater --shell /usr/sbin/nologin translater
sudo install -o root -g root -m 0755 translater /usr/local/bin/translater
sudo install -d -o translater -g translater -m 0700 /var/lib/translater
sudo install -d -o root -g translater -m 0750 /etc/translater
sudo install -o root -g root -m 0600 .env.example /etc/translater/translater.env
sudoedit /etc/translater/translater.env
sudo -u translater env DB_PATH=/var/lib/translater/translater.db /usr/local/bin/translater add-user tisch
sudo -u translater env DB_PATH=/var/lib/translater/translater.db /usr/local/bin/translater make-admin tisch
```

`ORIGIN` auf die genaue Adresse wie `https://dolmetscher.example.org` ohne abschließenden Schrägstrich setzen. Zunächst `MODE=demo` lassen. Die Anwendung liest die Prozessumgebung. Nur systemd lädt die angegebene Umgebungsdatei automatisch. Bei abweichendem DB-Pfad auch den CLI-Aufruf und die Schreibrechte des Dienstes anpassen. Weitere Konten im Bereich Benutzer anlegen.

### Dienst und HTTPS

```sh
sudo install -m 0644 translater.service /etc/systemd/system/translater.service
sudo systemd-analyze verify /etc/systemd/system/translater.service
sudo systemctl daemon-reload
sudo systemctl enable --now translater
sudo systemctl status translater
sudoedit /etc/caddy/Caddyfile
```

Die [Caddyfile](Caddyfile) als Vorlage benutzen und die Beispieldomain ersetzen. Auf einem gemeinsam genutzten Caddy bestehende Sites erhalten und den globalen Log-Block passend zusammenführen. Er unterdrückt HTTP-Zugriffs- und Fehlerlogs für alle Sites. Keine Debug-, Body- oder Header-Protokollierung zuschalten. Caddy reicht den Host und [WebSocket-Upgrades](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy) an `127.0.0.1:8080` weiter.

```sh
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl reload caddy
curl -I https://dolmetscher.example.org/
```

Bei HTTP 403 Host, Protokoll und `ORIGIN` abgleichen. Nach Änderungen an Code oder eingebetteten Dateien erneut bauen, die Binärdatei installieren und den Dienst neu starten. Ein Neustart unterbricht laufende Gespräche.

### Zugänge für Tischmodus und Einzelmodus

Am einfachsten beide Zugänge unter **Admin → API-Zugänge** auf dem VPS speichern und testen. Danach unter **Betrieb** den gewünschten Modus wählen. Die folgenden Umgebungsvariablen sind die alternative Einrichtung bei einer neuen Installation ohne gespeicherte Admin-Einstellungen.

Erst nach erfolgreichem Demo-Test und mit eigenen Dienstkonten. Vor dem ersten Start alle am Tisch über die externe Verarbeitung informieren. Die App zeigt den Hinweis vor jeder Aufnahme an. Konto, Region, Kosten und Datenverarbeitungsbedingungen der Anbieter vor dem Einsatz prüfen.

* `DEEPGRAM_API_KEY` nur in die geschützte Umgebungsdatei eintragen. Das Konto muss EU-Streaming mit Nova-3 Multilingual unterstützen. Der Adapter nutzt fest `wss://api.eu.deepgram.com/v1/listen`, `mip_opt_out=true`, `model=nova-3`, `language=multi`, zweimal `language_hint`, `interim_results=true`, `endpointing=800` (Einzelmodus) und `diarize_model=v1`. Die [Sprachhinweise](https://developers.deepgram.com/docs/nova-3-language-prompting) sind keine Einschränkung auf genau diese Sprachen. Siehe [EU-Verarbeitung und Opt-out](https://developers.deepgram.com/trust-security/your-data) und [Sprechererkennung](https://developers.deepgram.com/docs/diarization).
* Im Google-Projekt Cloud Translation API v3 und Abrechnung aktivieren. Dem Dienstkonto Zugriff auf das allgemeine Modell geben, z. B. über `roles/cloudtranslate.user`. `GOOGLE_PROJECT_ID` eintragen. Die Service-Account-JSON mit privatem RSA-Schlüssel im PKCS#8-Format außerhalb des Repos unter `/etc/translater/google.json` ablegen, Eigentümer `root:translater` und Modus `0640`. `GOOGLE_APPLICATION_CREDENTIALS` zeigt auf diese Datei. Die Implementierung unterstützt explizit diesen Dateityp. OAuth-Token holt sie ohne Gesprächsinhalte von `oauth2.googleapis.com/token`. Text geht nur an `translate-eu.googleapis.com` mit `locations/europe-west1`, `models/general/nmt` und `text/plain`. Siehe [EU-Endpunkt und Location](https://docs.cloud.google.com/translate/docs/advanced/endpoints) sowie [translateText und NMT](https://docs.cloud.google.com/translate/docs/reference/rest/v3/projects.locations/translateText).
* Nur für das separate Experiment am Einzelgerät [Stimmtrennung einrichten](separator/README.md), `MODE=table` setzen und `sudo systemctl restart translater` ausführen. Zum isolierten Test der beiden Cloud-Dienste gibt es weiterhin `MODE=live` für einen einzelnen Audiokanal ohne Stimmtrennung. Im Tischmodus gehen vier getrennte Kanäle mit 16 kHz und `multichannel=true` an Deepgram. Die lokale Trennung ersetzt dann `diarize_model=v1`. Das kann die Kosten erhöhen. Kein automatischer Wechsel auf Einzelmodus, globale Sprachdienste oder Demo.

## Ablauf und Grenzen

* Der Browser fordert das Mikrofon erst per Startgeste an. Er verwendet die Abtastrate des `AudioContext` nach der Browser-Audioverarbeitung. Der Worklet-Eingang wird auf Mono gemischt. Jede binäre Nachricht enthält genau 20 ms PCM16 Little Endian, also `2 × sampleRate / 50` Bytes. 44,1 kHz ergeben 1764 Bytes. Erlaubt sind 8–96 kHz in durch 50 teilbaren Schritten. Der Server prüft Länge und Rate. Im einfachen Live-Modus behält er die Rate bei, am gemeinsamen Tisch sendet er 16 kHz. Der Browser schickt erst nach der Bereitschaftsmeldung Ton.
* Der Einzelmodus sammelt die von Deepgram [bestätigten Abschnitte](https://developers.deepgram.com/docs/understand-endpointing-interim-results) bis zur erkannten Sprechpause (`speech_final`, standardmäßig 800 ms Stille). Der bestätigte Anfang bleibt neben dem vorläufigen Ende sichtbar. Bei erkennbaren Sprecher- oder Sprachwechseln entstehen getrennte Beiträge. Innerhalb einer Meldung werden Wörter nur mit passenden Wortdaten und Zeitstempeln aufgeteilt. Ohne sichere Sprachangabe bleibt die manuelle Wahl. Nach 1,5 s ohne neue Textmeldung oder spätestens 6 s nach dem ersten stabilen Teil gibt die App den bestätigten Text zur Übersetzung frei. Die Spracherkennung selbst und das Übersetzen brauchen zusätzliche Zeit.
* Im Einzelmodus erscheint ein Buchstabe nur bei einheitlicher Deepgram-Sprecher-ID für alle Wörter eines Beitrags. Bei lokaler Stimmtrennung vergibt der lokale Trenndienst die Spuren A–D. Die Abschnitts-ID berücksichtigt zusätzlich zum Zeitstempel die Spur. Drei Übersetzungen können parallel laufen. Sprecherzuordnungen gelten nur im aktuellen Stream und können falsch sein. Die Demo simuliert die Spuren mit festen Beispielen.
* Pro Konto ein Stream. Vorgaben für neue Installationen sind `STREAM_MINUTES=120` (1–120) pro Verbindung und `DAILY_MINUTES=120` (1–1440) pro UTC-Tag. Bestehende Werte bleiben erhalten. Für zwei Stunden **Admin → Betrieb → Minuten pro Gespräch** auf 120 setzen und im Tageslimit sowie im individuellen Kontolimit genügend Zeit freihalten. Die SQLite-Zählung reserviert je angefangene fünf Sekunden Verbindungszeit inklusive Demo und Aufbau. Sie ist keine Anbieterabrechnung. Bei fehlerhaften Frames, Audioüberlast oder Netzverlust endet die Verbindung. Ein stiller Verbindungsverlust kann mehrere Sekunden unbemerkt bleiben. Bereits ans Netz übergebene Frames lassen sich nicht zurückholen.
* Pro Live-Gespräch können drei Übersetzungen parallel laufen. Der Verlauf wird nach Startposition geordnet, doppelte stabile Ergebnisse werden ignoriert. Vorläufiger Text wird nie übersetzt. Ein Fehler oder eine volle Warteschlange betrifft nur den jeweiligen Beitrag. „Erneut übersetzen“ startet einen manuellen Versuch, der erneut kostenpflichtig sein kann. Eine manuelle Sprachkorrektur kann pro Richtung eine Übersetzung anfordern. Erfolgreiche Ergebnisse werden für die letzten 300 Beiträge im RAM vorgehalten. Frühere Beiträge bleiben im Verlauf lesbar, ohne Korrekturknöpfe und ohne Abbruch bei 2.000 Beiträgen.
* Pause, Stopp, Verlassen der Seite oder Ausfall verwerfen offene Ergebnisse, schließen die Verbindung und beenden die Tonspur. Kein automatischer Wiederanlauf. Nach Unterbrechungen erneut starten und ggf. in den Website-Einstellungen von Safari das Mikrofon erlauben. Auch nach einem Tabwechsel oder beim manuellen Sperren kann Ton weiter übertragen werden. Im Vordergrund bittet die App den Browser, die automatische Displaysperre auszusetzen. iOS kann Mikrofon, Audioverarbeitung oder Netzwerk trotzdem anhalten. Nach dem Entsperren Status prüfen und bei einer Unterbrechung bewusst neu starten.
* SQLite enthält Konten, Salt/Argon2id-Hash (64 MiB, 3 Iterationen, 2 Threads), Sitzungsdigests, Tageszähler, Einstellungen, verschlüsselte Dienstzugänge und bis zu 200 Verwaltungsänderungen mit Zeit, Aktionsart und Konto-IDs. Keine Audiodaten oder Transkripte. Sitzungen laufen nach 12 Stunden ab und lassen sich im Adminbereich widerrufen. Laufende Streams prüfen die Sitzung alle zwei Sekunden. Cookies verwenden `__Host-`, Secure, HttpOnly und SameSite=Strict. Login-Limit pro Prozess und Minutenfenster 5 Versuche pro Name, insgesamt 20, bis zu zwei parallele Login-Hashes. Kein öffentlicher Registrierungsweg.
* Die Anwendung protokolliert weder Gesprächsinhalte noch Schlüssel. Audio wird nur kurz gepuffert. Der Korrekturspeicher wird spätestens beim Streamende verworfen. Die Ansicht bleibt im Browser bis Leeren, Verlassen, Neuladen oder Abmelden. Kein persistenter Verlauf und kein Export. Das Verhalten externer Dienste ist gesondert zu prüfen.

## Gesprächsprofile und Auswertung ab v0.5.2

**Admin → Betrieb → Sprechpause bis zum Satzende** steuert die Deepgram-Einstellung `endpointing` für neue Gespräche. Automatisch behält 800 ms bei einem Kanal und 300 ms mit Stimmtrennung bei. Die Profile Schnell (400 ms), Ausgewogen (800 ms) und Diskussion (1.200 ms) setzen den jeweiligen Wert für beide Betriebsarten. Die Grenzen für das Sammeln bestätigter Fragmente bleiben unverändert. Zum Vergleich zwei Durchgänge mit denselben Sätzen, Pausen und Geräten durchführen. Neben der Zeit auch fehlende Wörter und unnötige Teilungen prüfen.

**Am Einzelgerät** auf eine Stimme tippen, Namen eingeben und speichern. Leeres Speichern stellt das ursprüngliche Label wieder her. Die Zuordnung gilt in diesem Tab für alle Karten des laufenden Streams, einschließlich bereits sichtbarer Beiträge. Beim Pausieren oder Stoppen bleiben die Karten lesbar. Ein neuer Stream startet ohne Namenszuordnung. Kein Name wird dafür an den Server geschickt.

**Am gemeinsamen Tisch** zeigt ein stabiler Live-Beitrag beispielsweise „Mikrofon Anna“, wenn dieses Gerät zwischen erstem und letztem erkannten Wort mindestens zwei Drittel der 20-ms-Blöcke geliefert hat. Die Zuordnung bleibt auch nach einer Korrektur erhalten. Bei uneindeutiger Quelle oder fehlenden Zeitdaten entfällt der Mikrofonname. Die Beschriftung beschreibt das gewählte Gerät. Eine andere Person kann im selben Mikrofon zu hören sein.

Ab v0.6.0 lassen sich im Verlauf mit **A−** und **A+** drei Schriftgrößen einstellen. Bei ungeklärter Sprache und ausstehender Übersetzung bleibt das Original zum Korrigieren sichtbar. Beim Zurückscrollen erscheint **Zum neuesten Beitrag**. Alle Einstellungen gelten nur in diesem Tab.

Nach Stopp, Pause oder Unterbrechung zeigt das Hauptgerät unter **Letztes Gespräch** die zuletzt empfangenen Zahlen für den beendeten Live-Stream. Nur erfasste Abschnitte zählen. Bei Verbindungsverlust können letzte Ergebnisse fehlen. Beim Fortsetzen beginnt eine neue Messung. **Leeren** blendet den lokalen Bericht aus und leert den Verlauf. Gäste erhalten keinen Bericht. Demo und Mikrofontest erzeugen keine Messwerte.

**Admin → Nutzung → Übersetzungszeit** zeigt die letzten 20 beendeten Live-Streams mit erkannten Abschnitten, neueste zuerst. Jeder stabile Abschnitt zählt einmal. Der Server verknüpft das Ende des letzten von Deepgram erkannten Wortes mit der Ankunft des betreffenden Audioblocks, am Tisch mit der Ausgabe der Mikrofonwahl. Für getrennte Spuren zieht er 400 ms Vorlauf von der Erkennungszeitachse ab. Die Messung endet, sobald die erste Übersetzung im Server vorliegt. Sie umfasst keine Übertragung vom Handy zum Server, keine Wartezeit vor der Mikrofonwahl und keine Darstellung in Safari.

Manuelle Sprachwahl vor dem ersten Ergebnis, Übersetzungsfehler und bei Stopp offene Abschnitte zählen als Fehlschläge. Wiederholungen und nachträgliche Korrekturen erzeugen keine zweite Messung. Ohne passende Zeitmarke zählt auch eine erfolgreiche Übersetzung nicht zum Drei-Sekunden-Ziel. Median und P90 berücksichtigen solche Abschnitte wie unendlich lange Zeiten, angezeigt als Strich, falls der jeweilige Wert nicht messbar ist. Der Mittelwert berücksichtigt nur gemessene Zeiten. Vollständig überhörte Beiträge und inhaltliche Fehler sind nur im manuellen Test erkennbar.

Die neue SQLite-Tabelle `performance` enthält nur numerische Summen, Zeitwerte, Betriebsart, Pauseneinstellung und eine laufende Nummer. Sie enthält keine Konto- oder Gerätekennung. Die letzten 60 Sekunden Blockzeitpunkte und Mikrofonzuordnungen liegen in einem flüchtigen Ringpuffer. Die Tabelle `speech_profile` enthält die Pauseneinstellung. Demo und Mikrofontest erzeugen keine Gesprächsauswertung.

## Tests und Abnahme

Der Workflow [Tests](.github/workflows/test.yml) prüft bei Pushes und Pull Requests Go-Module, Go-Tests und Vet, JavaScript und AudioWorklet, synthetische Python-Signale sowie die Chrome-Demo mit simulierten Mikrofonen. Die Tests brauchen keine produktiven Zugangsdaten. Der VPS-Updater arbeitet unabhängig von GitHub Actions.

```sh
go test ./...
go vet ./...
node --test tests/audio.cjs
```

Go-Tests nutzen flüchtige Datenbanken, echte lokale WebSockets, simulierte Provider und einen HTTP-Testtransport. Sie decken beide Richtungen, Wechsel, Korrektur, Reihenfolge, Wiederholungen, Widerruf, Limits, Stopp und Neustart ab. Der Chrome-Test öffnet für den Mikrofontest vier getrennte Browserinstanzen mit simulierten Geräten. Der isolierte Benchmark `go test -run '^$' -bench FourPhones -benchmem .` misst nur die Auswahl für einen 20-ms-Block. Die Node-Tests prüfen die Worklet-Ausgabe bei vier Abtastraten. Für den optionalen End-to-End-Test mit Chrome, aktuellem Node.js und simuliertem Mikrofon unter Ubuntu zusätzlich ausführen.

```sh
npm install --prefix /tmp/zweiklang-test --ignore-scripts playwright-core@1.66.0
NODE_PATH=/tmp/zweiklang-test/node_modules BROWSER_TEST=1 go test -count=1 -run '^TestBrowser$' -v .
```

### Manueller iPhone-Test in Safari

**Mehrere Telefone** zuerst mit drei bis vier Geräten den obigen Mikrofontest ausführen. Auch einen falschen Code, Sperren, Entfernen, spätes Beitreten samt Korrektur eines früheren Beitrags und einen Netzabbruch prüfen. Danach den Live-Test unten pro Netz mit automatischem Mikrofonwechsel wiederholen. Dieselbe Stimme nah an zwei Telefonen und absichtliche Wiederholungen testen, fehlende oder doppelte Sätze mitzählen. Die Tests für den gemeinsamen Tisch separat auswerten. Ein echter Mehrgerätetest und die Last auf dem VPS sind offen.

Für die optionale lokale Stimmtrennung ist der [zusätzliche Test mit zwei und drei überlappenden Stimmen](separator/README.md#test-am-tisch) erforderlich. Der folgende Ablauf prüft zunächst die Basisfunktion.

Für den zweistündigen Test im Einzelmodus vorher prüfen, ob beim Google-Projekt ausreichend Zeichen und bei Deepgram ausreichend Guthaben verfügbar sind. Die Tagesminuten müssen auch zuvor verbrauchte Zeit abdecken. Über die vollen 120 Minuten regelmäßig schnelle Sprecherwechsel, kurze Denkpausen (300–600 ms), ununterbrochene Redebeiträge und Wechsel Deutsch/Russisch testen. Prüfen, ob ein bestätigter Satzanfang sichtbar bleibt, die letzten Wörter ankommen und der Verlauf bedienbar bleibt. Parallel gesprochene Wörter können bei einer einzigen Tonspur weiterhin fehlen. Der automatisierte Test simuliert 7.200 zeitlich aufeinanderfolgende Beiträge und prüft die Verarbeitung der Erkennungsergebnisse. Ein echter zweistündiger iPhone-Test steht aus.

1. iPhone-Modell, iOS-Version, Datum und Netz festhalten. Drei bis vier Personen sitzen am Tisch. Das Telefon liegt in der Mitte. Mit HTTPS zuerst im WLAN, dann bei ausgeschaltetem WLAN über Mobilfunk testen.
2. In der Demo anmelden, Sprachtausch und Verlauf prüfen. Mikrofontest aktivieren, Berechtigung erst verweigern, dann in Safari erlauben und neu starten. Kontrollieren, dass vor Start und nach Pause, Stopp und Logout kein Aufnahmeindikator der Seite aktiv ist.
3. Im Live-Modus mit Einverständnis aller Beteiligten je Netz **40 klare Beiträge**, 20 je Richtung, mit häufigen Wechseln sprechen. Satzenden durch kurze Pausen trennen. Vorläufigen Text, einmalige Übersetzung, Richtung und Reihenfolge prüfen. Bei unklarer Sprache manuell wählen. Sprecherlabels nur als Hinweise bewerten.
4. Eine zweite Person misst mit einer Stoppuhr vom hörbaren Satzende bis zum vollständigen sichtbaren Zieltext. Bei mehreren Abschnitten zählt der letzte erforderliche Teil. Nur Nummer, Richtung, Netz, Dauer und Fehlerstatus erfassen. Fehlende, unvollständige oder falsche Übersetzungen sowie nötige manuelle Eingriffe als Fehlschläge mitzählen. Keine Audioaufzeichnung erforderlich. Grenzfälle als solche markieren.
5. Während des GPU-Starts und im laufenden Gespräch am Notebook den Tab für 30 Sekunden wechseln. Auf dem iPhone bei laufender Übersetzung den Bildschirm manuell sperren und mit Zustimmung der Runde einen erkennbaren Testsatz sprechen. Nach dem Entsperren Status und Verlauf prüfen. Unterbrechungen je iOS-Version und Netz dokumentieren. Zusätzlich Netz trennen, wiederherstellen, Bildschirm sperren, Safari wechseln und Mikrofonberechtigung entziehen. Auf die Unterbrechungsanzeige achten. Kein automatisches Fortsetzen. Neu starten und auf alte Beiträge oder doppelte Zeilen prüfen. Während laufender Aufnahme abmelden, anschließend Zurück-Navigation prüfen.

| Netz | klare Beiträge | korrekt in ≤ 3 s | Anteil | p90 | Stand |
| --- | ---: | ---: | ---: | ---: | --- |
| WLAN | 0 | – | – | – | offen |
| Mobilfunk | 0 | – | – | – | offen |

Ziel je Netz mindestens 36 von 40 in höchstens drei Sekunden. Für p90 Zeiten sortieren und den 36. Wert nehmen, Fehlschläge als unendlich zählen. **Keine echten Latenzwerte gemessen.** Lokal unter Windows wurden die Go- und Worklet-Tests, der Chrome-Demotest bei 390 × 844 mit simuliertem Mikrofon und der Linux-amd64-Build geprüft. Ubuntu-Dienst, Caddy, iPhone, Anbieterzugriff, Qualität und Latenz stehen aus.

## Nächste Schritte

1. **Glossar** mit sprachpaarspezifischen Fachbegriffen und Tests für beide Richtungen. Vorab EU-Kompatibilität prüfen.
2. **Vorlesen auf Tipp** pro Übersetzung mit expliziter Wiedergabe und Schutz vor erneuter Mikrofonaufnahme.
3. **Freiwilliger Export** der ausgewählten sichtbaren Beiträge lokal nach ausdrücklicher Bestätigung, ohne serverseitiges Archiv.

Weitere Sprachpaare erst nach Adapter-, Demo- und beidseitigen iPhone-Tests in `pairs` freigeben. Bis dahin bleiben Englisch und Italienisch ausgeblendet.
