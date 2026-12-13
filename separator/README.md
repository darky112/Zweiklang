# Tischmodus mit einem iPhone

Für einen VPS ohne ausreichende CPU-Leistung gibt es ab Version 0.5.1 den [optionalen Modal-T4-Test](MODAL.md). Dafür den folgenden lokalen Dienst nicht installieren. Für mehrere Telefone ohne Stimmtrennung reicht der [gemeinsame Tisch](../README.md#gemeinsamer-tisch-ab-version-050).

**Experimenteller Stand.** Zwei oder drei gleichzeitig gesprochene Beiträge sollen getrennt, je Sprache übersetzt und je einer Stimme zugeordnet werden. Es gibt keine Messung mit echtem iPhone-Ton, den trainierten Modellen oder den Cloud-Diensten. Die lokale Demo simuliert nur die Anzeige. Eine Abnahme als zuverlässiger Dolmetscher steht aus.

## Signalweg

1. Safari schickt einen Monokanal zum Go-Server. Er verbindet sich mit einem privaten Unix-Socket auf demselben Ubuntu-Rechner. Für diese erste Version bedient der Dienst einen Tisch zur Zeit.
2. Der lokale Python-Dienst konvertiert auf 16 kHz. [pyannote/separation-ami-1.0](https://huggingface.co/pyannote/separation-ami-1.0) liefert Aktivitätswerte und bis zu drei getrennte Signale **pro Fünf-Sekunden-Fenster**. Das Fenster wandert alle 800 ms und ist anfangs mit Stille gefüllt. Es gibt 400 ms Vorlauf für die Analyse. Rechnerisch entstehen so 400–1200 ms Verzögerung vor Modelllauf, Netzwerk, Erkennung und Übersetzung. Die Qualität der Randbereiche muss geprüft werden.
3. Die Reihenfolge der Modellausgänge kann wechseln. Der Dienst vergleicht die überlappenden Tonabschnitte und erstellt mit [SpeechBrain ECAPA](https://huggingface.co/speechbrain/spkrec-ecapa-voxceleb) temporäre Merkmale der Stimmen. Die Zuordnung zu vier Spuren A–D erfolgt nach Ähnlichkeit. Diese Werte verlassen den lokalen Dienst nicht und werden nach Ende der Verbindung verworfen. Ein Neustart setzt die Zuordnung zurück. Es findet keine Namenszuordnung statt. Vor dem Test alle Beteiligten über die Verarbeitung ihrer Stimmen informieren und Zustimmung einholen.
4. Go sendet vier synchrone PCM16-Kanäle an [Deepgram EU mit Multichannel](https://developers.deepgram.com/docs/multichannel). Leere Spuren enthalten Stille. Google erhält stabile Texte mit bekannter Ausgangssprache. Die Zuordnung erfolgt nach Spur und Zeit, auch bei gleicher Startzeit. Der Tageszähler zählt Verbindungszeit. Anbieter können pro Audiokanal und pro übersetztem Zeichen abrechnen. Tarife und Kontingent vorab prüfen.
5. Bei fehlendem oder zu langsamem Trenndienst endet der Stream. Die ursprüngliche Mischung wird im Tischmodus niemals ersatzweise an Deepgram gesendet. Stopp verwirft auch die noch nicht verarbeiteten Randabschnitte.

**Grenzen:** Vier verschiedene Personen innerhalb eines Fünf-Sekunden-Fensters können das Modell überfordern, selbst wenn gerade nur zwei gleichzeitig reden. Hall, sehr leise Beiträge, kurze Zwischenrufe und ähnliche Stimmen können zu Verwechslungen, fehlenden oder doppelten Wörtern führen. Die Zuordnungsschwellen sind experimentell. Eine einzelne gemischte Aufnahme garantiert keine vollständige Rekonstruktion.

## Installation auf Ubuntu 24.04 x86_64 mit Python 3.12

Das Go-Programm und die in der [Hauptanleitung](../README.md) beschriebenen API-Zugänge müssen bereits funktionieren. Für den ersten Versuch bleibt der Einzelmodus aktiv. Die automatische Aktualisierung des Go-Programms installiert diesen separaten Dienst nicht.

1. Im eigenen Hugging-Face-Konto die [Modellbedingungen](https://huggingface.co/pyannote/separation-ami-1.0) prüfen und bei Zustimmung den Modellzugang freischalten. Einen [Lesetoken](https://huggingface.co/settings/tokens) für den Download vorbereiten. Schreibrechte sind unnötig. Wer einen eingeschränkten Token anlegt, muss das Lesen des freigeschalteten Modells erlauben. Die Kennung niemals in einen Shell-Befehl, ins Repo oder in den Chat schreiben.
2. Im Projektordner unter Windows mit PowerShell die fünf Installationsdateien übertragen. Im Beispiel SERVER_IP ersetzen. SHA256 mit dem Wert nach der Übertragung vergleichen.

```powershell
tar.exe -czf zweiklang-stimmen.tar.gz -C separator setup.sh worker.py test_worker.py requirements.txt translater-separator.service
Get-FileHash .\zweiklang-stimmen.tar.gz
scp .\zweiklang-stimmen.tar.gz root@SERVER_IP:/root/
```

3. Per SSH als root auf dem VPS arbeiten. Bei abweichender Prüfsumme abbrechen. Die Installation benötigt einige GB Speicher und Netzwerkzugang. Das Skript legt das Dienstkonto `translater-separator` an. Abhängigkeiten und Modelle werden mit diesem Konto installiert. Der Python-Dienst verwendet das Verzeichnis `/var/lib/translater-models` und hat im laufenden Betrieb keinen externen Netzwerkzugriff. Die Modelle können ausführbare Bestandteile enthalten. Nur die vorgesehenen, vertrauenswürdigen Quellen verwenden.

```bash
cd /root
sha256sum zweiklang-stimmen.tar.gz
mkdir -p -m 700 /root/zweiklang-stimmen
tar -xzf zweiklang-stimmen.tar.gz -C /root/zweiklang-stimmen
cd /root/zweiklang-stimmen
bash setup.sh install
```

4. Nach erfolgreicher Paketprüfung den Modellabruf starten. Den Lesetoken ausschließlich bei der verdeckten Eingabe eingeben. Nach dem Download muss der Test ohne Token und ohne Modellzugriff im Internet laufen. Den ausschließlich für diesen Versuch erstellten Token kann man nach erfolgreichem Test auf Hugging Face widerrufen.

```bash
cd /root/zweiklang-stimmen
bash setup.sh prepare
```

5. Nach „Modelle geladen.“ mit `bash setup.sh start` zuerst den Offline-Test und bei Erfolg den Dienst starten. Wer nur den Test möchte, verwendet `bash setup.sh benchmark` vor dem Dienststart. Der Test berechnet pro Durchlauf die Trennung von Rauschen und drei Stimmmerkmale. Nach dem Aufwärmen werden zehn Durchläufe gemessen. Die neuntschnellste Messung (p90) muss unter 800 ms liegen, sonst bricht der Start ab. Werte knapp unter der Grenze lassen kaum Reserve. Das ist eine Abschätzung der lokalen Rechenzeit. Bei zu langsamer CPU im Einzelmodus bleiben. Erst nach einem erfolgreichen Vierkanal-Test über den Unix-Socket wird der Autostart aktiviert.

```bash
cd /root/zweiklang-stimmen
bash setup.sh start
```

6. Nach „Bereit“ unter **Admin → Betrieb** den Tischmodus speichern. Unter **API-Zugänge** die EU-Verbindung von Deepgram jetzt mit vier Kanälen testen. Safari neu laden. Vor Start muss „Tischmodus · experimentell“ sichtbar sein. Zunächst zehn Sekunden einzeln und dann zu zweit testen. Bei Problemen zurück in den Einzelmodus wechseln und die Seite neu laden.

Zur Diagnose außerhalb eines Gesprächs `bash /root/zweiklang-stimmen/setup.sh check` für den kurzen Test mit Stille ausführen. Dienststatus mit `systemctl status translater-separator --no-pager` und bei Startfehlern `journalctl -u translater-separator -n 30 --no-pager` prüfen. Keine Gesprächsinhalte oder Schlüssel weitergeben. Bei Speicherknappheit nach der Rückkehr zum Einzelmodus mit `systemctl disable --now translater-separator` den Dienst beenden. Das Skript ist eine Erstinstallation. Bei einer älteren Installation mit abweichenden Dienstkonten zuerst die Eigentümer der Verzeichnisse und die Dienstdatei prüfen.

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
