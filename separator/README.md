# Tischmodus mit einem iPhone

**Experimenteller Stand.** Zwei oder drei gleichzeitig gesprochene Beiträge sollen getrennt, je Sprache übersetzt und je einer Stimme zugeordnet werden. Es gibt keine Messung mit echtem iPhone-Ton, den trainierten Modellen oder den Cloud-Diensten. Die lokale Demo simuliert nur die Anzeige. Eine Abnahme als zuverlässiger Dolmetscher steht aus.

## Signalweg

1. Safari schickt einen Monokanal zum Go-Server. Er verbindet sich mit einem privaten Unix-Socket auf demselben Ubuntu-Rechner. Für diese erste Version bedient der Dienst einen Tisch zur Zeit.
2. Der lokale Python-Dienst konvertiert auf 16 kHz. [pyannote/separation-ami-1.0](https://huggingface.co/pyannote/separation-ami-1.0) liefert Aktivitätswerte und bis zu drei getrennte Signale **pro Fünf-Sekunden-Fenster**. Das Fenster wandert alle 800 ms und ist anfangs mit Stille gefüllt. Es gibt 400 ms Vorlauf für die Analyse. Rechnerisch entstehen so 400–1200 ms Verzögerung vor Modelllauf, Netzwerk, Erkennung und Übersetzung. Die Qualität der Randbereiche muss geprüft werden.
3. Die Reihenfolge der Modellausgänge kann wechseln. Der Dienst vergleicht die überlappenden Tonabschnitte und erstellt mit [SpeechBrain ECAPA](https://huggingface.co/speechbrain/spkrec-ecapa-voxceleb) temporäre Merkmale der Stimmen. Die Zuordnung zu vier Spuren A–D erfolgt nach Ähnlichkeit. Diese Werte verlassen den lokalen Dienst nicht und werden nach Ende der Verbindung verworfen. Ein Neustart setzt die Zuordnung zurück. Es findet keine Namenszuordnung statt. Vor dem Test alle Beteiligten über die Verarbeitung ihrer Stimmen informieren und Zustimmung einholen.
4. Go sendet vier synchrone PCM16-Kanäle an [Deepgram EU mit Multichannel](https://developers.deepgram.com/docs/multichannel). Leere Spuren enthalten Stille. Google erhält stabile Texte mit bekannter Ausgangssprache. Die Zuordnung erfolgt nach Spur und Zeit, auch bei gleicher Startzeit. Der Tageszähler zählt Verbindungszeit. Anbieter können pro Audiokanal und pro übersetztem Zeichen abrechnen. Tarife und Kontingent vorab prüfen.
5. Bei fehlendem oder zu langsamem Trenndienst endet der Stream. Die ursprüngliche Mischung wird im Tischmodus niemals ersatzweise an Deepgram gesendet. Stopp verwirft auch die noch nicht verarbeiteten Randabschnitte.

**Grenzen:** Vier verschiedene Personen innerhalb eines Fünf-Sekunden-Fensters können das Modell überfordern, selbst wenn gerade nur zwei gleichzeitig reden. Hall, sehr leise Beiträge, kurze Zwischenrufe und ähnliche Stimmen können zu Verwechslungen, fehlenden oder doppelten Wörtern führen. Die Zuordnungsschwellen sind experimentell. Eine einzelne gemischte Aufnahme garantiert keine vollständige Rekonstruktion.

## Ubuntu-Testaufbau

Vorausgesetzt sind der Benutzer `translater`, der aktuelle Go-Build, Caddy und die beiden API-Zugänge aus der [Hauptanleitung](../README.md). Nur der Tischmodus braucht Python. Die folgenden Schritte sind eine Anleitung für einen Testserver, noch nicht auf Ubuntu ausgeführt.

1. Mit eigenem Hugging-Face-Konto die [Modellbedingungen](https://huggingface.co/pyannote/separation-ami-1.0) prüfen und akzeptieren und einen [Lesetoken](https://huggingface.co/settings/tokens) mit Zugriff auf das Modell vorbereiten. Der Token wird nur beim Herunterladen benötigt.
2. Die CPU-Variante zuerst messen. Auf einem schwachen VPS kann die Berechnung deutlich zu lange dauern. Das Beispiel setzt Ubuntu mit Python 3.11 oder 3.12 voraus.

```sh
sudo apt install python3-venv libsndfile1 ffmpeg
sudo install -d -m 0755 /opt/translater-separator
sudo install -m 0644 separator/worker.py separator/requirements.txt /opt/translater-separator/
sudo install -d -m 0700 -o translater -g translater /var/lib/translater-models
sudo python3 -m venv /opt/translater-separator/venv
sudo /opt/translater-separator/venv/bin/python -m pip install --upgrade pip
sudo /opt/translater-separator/venv/bin/python -m pip install --index-url https://download.pytorch.org/whl/cpu torch==2.5.1 torchaudio==2.5.1
sudo /opt/translater-separator/venv/bin/python -m pip install -r /opt/translater-separator/requirements.txt
sudo /opt/translater-separator/venv/bin/python -m pip check
```

3. Modelle im Konto des Dienstes vorbereiten. Den Lesetoken ausschließlich bei der verdeckten Eingabe von `prepare` eingeben. Den folgenden Test im selben Terminal ausführen.

```sh
run_separator() {
  sudo -u translater env HOME=/var/lib/translater-models \
    HF_HOME=/var/lib/translater-models/hf PYANNOTE_CACHE=/var/lib/translater-models/pyannote \
    ECAPA_DIR=/var/lib/translater-models/ecapa HF_HUB_DISABLE_TELEMETRY=1 \
    HF_HUB_OFFLINE="$1" DEVICE=cpu OMP_NUM_THREADS=2 \
    /opt/translater-separator/venv/bin/python -B /opt/translater-separator/worker.py "$2"
}
run_separator 0 prepare
run_separator 1 benchmark
```

Der Test verwendet Rauschen und berechnet pro Durchlauf die Trennung und drei Stimmmerkmale. p90 sollte deutlich unter 800 ms liegen. Der Wert bewertet ausschließlich die lokale Rechenzeit. Bei zu langsamer CPU eine leistungsfähigere Maschine oder eine lokal verfügbare GPU mit passendem PyTorch und `DEVICE=cuda` im Test und im Dienst prüfen. Eine GPU ist im Beispiel nicht vorausgesetzt.

4. Dienst installieren und erst nach erfolgreichem Modellstart die App umschalten. Der systemd-Dienst hat keinen externen Netzwerkzugriff. Er lädt die im vorigen Schritt bereitgestellten Modelle aus dem lokalen Cache.

```sh
sudo install -m 0644 separator/translater-separator.service /etc/systemd/system/
sudo systemd-analyze verify /etc/systemd/system/translater-separator.service
sudo systemctl daemon-reload
sudo systemctl enable --now translater-separator
sudo systemctl status translater-separator
sudo test -S /run/translater-separator/audio.sock && echo bereit
```

Nach der Ausgabe `bereit` unter **Admin → API-Zugänge** beide Dienste einrichten und unter **Betrieb** den Tischmodus speichern. Alternativ bei einer Erstinstallation ohne gespeicherte Einstellungen mit `sudoedit /etc/translater/translater.env` den Wert `MODE=table` setzen und `sudo systemctl restart translater` ausführen. In Safari neu laden. Vor Start muss „Tischmodus · experimentell“ sichtbar sein. Fehlt der Socket, den Modellstart mit `sudo journalctl -u translater-separator -n 30` prüfen. Keine Gesprächsinhalte oder Schlüssel in Diagnoseberichte kopieren.

## Test am Tisch

Jeweils im WLAN und über Mobilfunk mit dem gleichen iPhone in der Tischmitte prüfen. Für jeden Lauf drei oder vier Personen mit festen Sitzplätzen einsetzen. Erst kurze Einzelbeiträge jeder Person zum Vergleich sprechen, dann jeweils mindestens zehn Runden mit zwei und zehn Runden mit drei gleichzeitig Sprechenden. Deutsch und Russisch abwechseln, auch gleichsprachige Überschneidungen einschließen. Kurze und längere Unterbrechungen sowie Rückkehr nach Pausen testen.

Jede Person nennt ein anderes, vorher festgelegtes Wort und eine Zahl in einem Satz. Eine beobachtende Person prüft die Spur, das Wort, die Zahl und die Übersetzung. Pro Stimme die Zeit vom Satzende bis zum vollständigen Zieltext messen. Auslassungen, falsche Zuordnungen, Duplikate und manuelle Eingriffe als Fehlschläge zählen. Nur anonyme Messwerte festhalten. Keine Aufnahmen oder dauerhaften Stimmprofile anlegen.

| Netz | Gleichzeitig | Beiträge | Korrekt zugeordnet und übersetzt in ≤ 3 s | Vollständige Runden | Stand |
| --- | ---: | ---: | ---: | ---: | --- |
| WLAN | 2 | 0 | – | – | offen |
| WLAN | 3 | 0 | – | – | offen |
| Mobilfunk | 2 | 0 | – | – | offen |
| Mobilfunk | 3 | 0 | – | – | offen |

Das bisherige Ziel von mindestens 90 % je Gruppe überprüfen. Zusätzlich die Zahl der Runden dokumentieren, in denen wirklich alle Beiträge richtig zugeordnet und übersetzt wurden. Bei überlappenden Stimmen kann ein guter Durchschnitt einzelne regelmäßig fehlende Stimmen verdecken.

## Automatisierte Tests

`go test ./...` prüft mit simuliertem Unix-Socket, vierkanaligem PCM und Deepgram-Ereignissen die Zeitgleichheit, Kanalzuordnung, Deduplizierung, Abbruch und den Schutz vor einem Rückfall auf gemischtes Audio. `python3 -B -m unittest discover -s separator -v` benötigt nur NumPy und SciPy. Diese Tests verwenden synthetische getrennte Signale, vertauschte Spuren, Pausen und einen simulierten Modellaufruf. Sie messen keine akustische Trennleistung.
