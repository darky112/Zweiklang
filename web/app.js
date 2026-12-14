'use strict'
const $ = id => document.getElementById(id)
const demo = document.body.dataset.mode === 'demo'
const pairs = Array.from($('pairs').content.children, el => el.dataset)
const names = new Map()
const partners = new Map()
for (const {a,b,left,right} of pairs) {
  names.set(a,left)
  names.set(b,right)
  for (const [x,y] of [[a,b],[b,a]]) {
    if (!partners.has(x)) partners.set(x, new Set())
    partners.get(x).add(y)
  }
}
function options(select, list, selected) {
  select.replaceChildren(...Array.from(list, code => new Option(names.get(code), code)))
  if (list.has(selected)) select.value = selected
}
options($('left'), new Set(partners.keys()), pairs[0].a)
function setPair(a,b) {
  $('left').value = a
  options($('right'), partners.get(a), b)
}
if (document.body.dataset.reversed === 'true') setPair(pairs[0].b,pairs[0].a)
else setPair(pairs[0].a,pairs[0].b)
$('left').onchange = () => setPair($('left').value,$('right').value)
$('swap').onclick = () => setPair($('right').value,$('left').value)

let current = null
let trial = null
initReading(names)
function noiseOptions(shared,check) {
  const mode = $('noise').value
  const comparing = !!trial || $('compare').checked
  $('noiseOptions').hidden = !!current || !!trial || (demo && !check && !$('micCheck').checked)
  $('noiseHelp').textContent = mode === 'ai'
    ? 'Der Server nutzt Pausen in den getrennten Spuren zur Rauschmessung. Leise Wörter können verloren gehen. Vier Audiokanäle und ggf. Modal kosten zusätzlich.'
    : mode === 'standard' ? 'Browserfilter für gleichmäßige Geräusche. Falls nicht bestätigt, dämpft ein Hochpass tiefe Störgeräusche.'
    : 'Browserfilter wird ausgeschaltet, soweit das Gerät es zulässt. Kein zusätzlicher Filter.'
  $('compareOption').hidden = demo || shared || mode === 'off'
  if (!trial && $('compareOption').hidden) $('compare').checked = false
  const visible = !!trial || $('compare').checked
  $('comparison').hidden = !visible
  $('cancelTrial').hidden = !!current || !trial
  if (!visible) return
  const round = trial?.scores.length || 0
  const label = (trial?.mode || mode) === 'ai' ? 'Adaptiv' : 'Standard'
  $('trialTitle').textContent = ['A · Ohne Filter','B · ' + label,'Vergleich abgeschlossen'][round]
  $('trialText').textContent = round < 2 ? trialPhrase : 'Wortübereinstimmung mit dem Testsatz'
  $('trialHelp').textContent = round < 2
    ? 'Nach „Live“ kurz still sein, den Satz einmal vorlesen, die Übersetzung abwarten und stoppen. Beide Durchgänge nutzen den normalen Live-Tarif. Abstand und Umgebung gleich lassen.'
    : 'Höher ist besser. Verglichen wird nur der erkannte deutsche Text. Zwei getrennte Aufnahmen können unterschiedlich ausfallen.'
  if (round < 2 && comparing) $('start').querySelector('span').textContent = round ? 'B mit Filter starten' : 'A ohne Filter starten'
  if (trial) {
    for (const id of ['shared','gpu','compute','noise','left','right','swap']) if ($(id)) $(id).disabled = true
    $('start').hidden = !!current || round === 2
    $('trialScores').replaceChildren(...trial.scores.map((v,i) =>
      element('p','',(i?'B':'A') + ' · ' + v.label + ' · ' + v.score + ' % · ' + v.count + ' Abschnitte')))
  }
}
function closeTrial() {
  trial = null
  $('compare').checked = false
  $('trialScores').replaceChildren()
  if ($('gpu')) $('gpu').checked = false
  if ($('noise').value === 'ai') $('noise').value = 'standard'
}
$('cancelTrial').onclick = () => { closeTrial(); status('Bereit') }
$('compare').onchange = setupDesk
$('noise').onchange = () => {
  if ($('noise').value === 'ai') $('gpu').checked = true
  setupDesk()
}
function setupDesk() {
  const shared = $('shared').checked
  const check = shared && $('soundTest').checked
  if (check && $('noise').value === 'ai') $('noise').value = 'standard'
  $('tableOptions').hidden = !shared
  $('processing').hidden = check
  const gpu = !check && !!$('gpu')?.checked
  $('micHint').hidden = demo && !check && !$('micCheck').checked
  if ($('gpu')) $('gpuNotice').hidden = !gpu
  $('gpuTip').hidden = shared || !gpu
  $('soloTip').hidden = shared || gpu
  if ($('separation')) $('separation').hidden = shared
  $('tableHint').textContent = check
    ? '3 Minuten mit automatischer Auswahl. Audio bleibt auf eurem Server und wird verworfen. Keine Cloud-Aufrufe. Das Tageslimit zählt mit.'
    : 'Gäste scannen den QR-Code und zeigen dir ihren Code. Alle freigegebenen Mikrofone senden an den Server. Er wählt automatisch ein Gerät aus. ' +
      (gpu ? 'Die Stimmtrennung arbeitet mit dem Ton dieses Geräts.' : 'Bitte nacheinander sprechen.')
  $('start').querySelector('span').textContent = check ? 'Mikrofone testen' : shared ? 'Tisch öffnen' : 'Live-Übersetzung starten'
  noiseOptions(shared,check)
}
$('shared').onchange = $('soundTest').onchange = setupDesk
if ($('micCheck')) $('micCheck').onchange = setupDesk
if ($('gpu')) $('gpu').onchange = () => {
  if (!$('gpu').checked && $('noise').value === 'ai') $('noise').value = 'standard'
  setupDesk()
}
setupDesk()
const noReply = 'Keine Antwort von Zweiklang. Bitte die Internetverbindung prüfen und neu starten.'
const permission = 'Bitte in Safari unter „Website-Einstellungen“ das Mikrofon erlauben und erneut starten.'
function status(state, detail = '') {
  $('state').textContent = state
  $('feedback').textContent = detail
  $('feedback').hidden = !detail
  $('mic').textContent = !current?.media ? 'Mikrofon aus' : current.ready ? 'Mikrofon aktiv' : 'Mikrofon bereit'
  $('warmup').hidden = !(current?.gpu && current.media && !current.ready)
  $('signal').hidden = !(current?.ready && current.media && !current.shared)
  $('connection').textContent = current?.ready ? 'Verbunden' : current ? 'Verbindet …' : 'Getrennt'
  const live = !!current
  $('status').classList.toggle('on', !!current?.ready)
  $('start').hidden = live
  $('start').querySelector('span').textContent = state === 'Pausiert' ? 'Fortsetzen' : 'Live-Übersetzung starten'
  $('pause').hidden = !current?.ready || current.shared || !!trial
  $('stop').textContent = live && !current.ready ? 'Start abbrechen' : current?.shared ? 'Tisch beenden' : '■  Stopp'
  $('stop').hidden = !live && state !== 'Pausiert'
  $('notice').hidden = live
  for (const id of ['left','right','swap','micCheck','shared','soundTest','hostName','gpu','compute','noise','compare']) if ($(id)) $(id).disabled = live || state === 'Pausiert'
  if (state !== 'Pausiert') setupDesk()
}
function stopMedia(media) { media?.getTracks().forEach(track => track.stop()) }
function retire(card) {
  if (!card) return
  card.querySelector('.choose')?.remove()
  const pending = card.querySelector('.pending')
  if (pending) pending.textContent = 'Ohne Übersetzung beendet'
  card.classList.add('archived')
}
function finish(state, detail) {
  const s = current
  if (trial && state === 'Gestoppt' && s?.ready && s.cards.size) {
    const text = [...s.cards].sort((a,b)=>a[0]-b[0]).map(([,card])=>card.querySelector('.original').textContent).join(' ')
    trial.scores.push({label:s.filterLabel,score:phraseScore(text),count:s.cards.size})
  }
  if (!trial && state !== 'Pausiert' || state === 'Abgemeldet') closeTrial()
  resetInput()
  $('rename').close()
  for (const button of $('history').querySelectorAll('button.voice')) button.replaceWith(button.textContent)
  clearDesk()
  current = null // Invalidate all pending permission, socket and worklet callbacks first.
  if (s) {
    stopDevice(s)
    clearInterval(s.timer)
    clearInterval(s.waitTimer)
    clearTimeout(s.startup)
    s.lock?.release().catch(() => {})
    if (s.node) s.node.port.onmessage = null
    stopMedia(s.media)
    try { s.source?.disconnect(); s.node?.disconnect() } catch { /* already disconnected */ }
    s.ctx?.close().catch(() => {})
    if (s.ws) {
      s.ws.onopen = s.ws.onmessage = s.ws.onerror = s.ws.onclose = null
      s.ws.close()
    }
    for (const card of s.cards.values()) retire(card)
  }
  $('partial').hidden = true
  $('partial').textContent = ''
  $('empty').hidden = !!$('history').childElementCount
  status(state, detail)
  if (s?.report && state !== 'Abgemeldet') showReport(s)
  updateJump()
}
function showReport(s) {
  const p = s.report
  const seconds = ms => ms < 0 ? '–' : (ms/1000).toLocaleString('de-DE',{minimumFractionDigits:2,maximumFractionDigits:2}) + ' s'
  const percent = 100*p.Fast/p.Total
  $('reportRate').textContent = percent.toLocaleString('de-DE',{maximumFractionDigits:1}) + ' % in ≤ 3 s'
  $('reportMeta').textContent = [s.shared ? 'Tisch' : 'Einzelgerät',s.device || (s.gpu ? 'Modal' : ''),s.filterLabel,p.Total + (p.Total === 1 ? ' Abschnitt' : ' Abschnitte')].filter(Boolean).join(' · ')
  $('speed').value = percent
  $('fastCount').textContent = p.Fast + ' von ' + p.Total + ' in ≤ 3 s'
  $('median').textContent = seconds(p.Median)
  $('p90').textContent = seconds(p.P90)
  $('misses').textContent = (p.Total-p.Fast-p.Unknown-p.Failed) + ' langsamer · ' + p.Failed + ' ohne automatisches Ergebnis · ' + p.Unknown + ' ohne Zeitmarke'
  $('report').hidden = false
  $('report').open = true
}

function clearHistory() {
  $('report').hidden = true
  $('history').replaceChildren()
  $('latest').hidden = true
  $('readOptions').hidden = true
  if (current) {
    // Include unfinished tracks so late final results cannot restore cleared text.
    const partialIDs = [...current.partial.values()].map(m => m.ID)
    current.cleared = Math.max(current.cleared, ...current.cards.keys(), ...partialIDs)
    current.cards.clear()
    current.partial.clear()
    renderPartial(current)
  }
  $('clear').hidden = true
  $('empty').hidden = false
}
$('clear').onclick = clearHistory
$('pause').onclick = () => finish('Pausiert')
$('stop').onclick = () => finish('Gestoppt')
$('logout').onsubmit = () => { finish('Abgemeldet'); clearHistory() }
function interrupt(reason) { if (current) finish('Unterbrochen', reason) }
window.addEventListener('offline', () => interrupt('Das Gerät meldet keine Internetverbindung. Sobald es wieder online ist, bitte neu starten.'))
window.addEventListener('pagehide', () => { interrupt('Die Seite wurde verlassen. Bitte neu starten.'); clearHistory() })
window.addEventListener('pageshow', event => { if (event.persisted) location.reload() })

function element(tag, cls, value, lang) {
  const el = document.createElement(tag)
  el.className = cls
  el.textContent = value
  if (lang) el.lang = lang
  return el
}
function voiceName(s,id) {
  return s.aliases.get(id) || (demo ? 'Demo ' : 'Stimme ') + id
}
$('history').addEventListener('click', event => {
  const button = event.target.closest('button.voice')
  if (!button || !current || current.shared) return
  const id = button.dataset.speaker
  $('rename').dataset.speaker = id
  $('renameTitle').textContent = 'Stimme ' + id + ' benennen'
  $('alias').value = current.aliases.get(id) || ''
  $('rename').showModal()
})
$('cancelRename').onclick = () => $('rename').close()
$('rename').onclose = () => { $('alias').value = '' }
$('renameForm').onsubmit = () => {
  if (!current) return
  const id = $('rename').dataset.speaker
  current.aliases.set(id,$('alias').value.trim())
  for (const button of $('history').querySelectorAll('button.voice')) {
    if (button.dataset.speaker === id) button.textContent = voiceName(current,id)
  }
  renderPartial(current)
}

function show(s, m) {
  if (s.cleared >= m.ID) return
  $('empty').hidden = true
  if (m.Type === 'partial') {
    s.partial.set(m.Track,m)
    $('clear').hidden = false
    $('partial').hidden = false
    renderPartial(s)
    return
  }
  if (m.ID >= s.partial.get(m.Track)?.ID) {
    s.partial.delete(m.Track)
    renderPartial(s)
  }
  if (m.Type === 'dismiss') return
  const list = $('history')
  const nearEnd = nearLatest()
  if (m.Retire != null) {
    retire(s.cards.get(m.Retire))
    s.cards.delete(m.Retire)
  }
  let card = s.cards.get(m.ID)
  if (!card) {
    card = document.createElement('article')
    const after = [...s.cards.keys()].filter(id => id > m.ID)
    list.insertBefore(card, after.length ? s.cards.get(Math.min(...after)) : null)
    s.cards.set(m.ID,card)
  }
  const label = m.Lang ? names.get(m.Lang) + ' → ' + names.get(m.Target) : 'Sprache unklar'
  const choice = element('div','choose',m.Lang ? 'Original' : 'Bitte wählen')
  function choose(lang) {
    if (current === s && s.ws.readyState === WebSocket.OPEN)
      s.ws.send(JSON.stringify({Type:'choose',ID:m.ID,Lang:lang}))
  }
  for (const lang of s.langs) {
    const button = element('button','',names.get(lang))
    button.setAttribute('aria-pressed',String(m.Lang === lang))
    button.onclick = () => { if (m.Lang !== lang) choose(lang) }
    choice.append(button)
  }
  if (m.Failed) {
    const retry = element('button','retry','Erneut übersetzen')
    retry.onclick = () => choose(m.Lang)
    choice.append(retry)
  }
  const direction = element('small','direction',label)
  if (m.Microphone) direction.append(' · Mikrofon ' + m.Microphone)
  if (m.Speaker && !s.shared) {
    const button = element('button','voice',voiceName(s,m.Speaker))
    button.dataset.speaker = m.Speaker
    button.title = 'Stimme benennen'
    direction.append(' · ',button)
  } else if (m.Speaker && (!m.Microphone || m.Track)) {
    direction.append(' · ' + (demo ? 'Demo ' : 'Stimme ') + m.Speaker)
  }
  card.replaceChildren(direction,
    element('p','original',m.Text,m.Lang),
    element('p',m.Translation ? 'translation' : 'pending',
      m.Translation || (m.Failed ? 'Übersetzung fehlgeschlagen' : m.Lang ? 'Übersetze …' : 'Welche Sprache wurde gesprochen?'),m.Translation && m.Target),choice)
  $('clear').hidden = false
  $('readOptions').hidden = false
  filterCard(card)
  if (nearEnd) jumpToLatest()
  else updateJump()
}

function renderPartial(s) {
  const lines = [...s.partial.values()].sort((a,b) => a.ID-b.ID)
  $('partial').replaceChildren(...lines.map(m =>
    element('div','', (m.Speaker ? voiceName(s,m.Speaker) + ' · ' : '') + m.Text + ' …',m.Lang)))
  $('partial').hidden = lines.length === 0
}

function showWarmup(s) {
  const start = performance.now()
  const tick = () => {
    const seconds = Math.floor((performance.now() - start) / 1000)
    $('elapsed').textContent = Math.floor(seconds/60) + ':' + String(seconds%60).padStart(2,'0')
  }
  tick()
  s.waitTimer = setInterval(tick,1000)
}

// Only the latest peak is retained. The meter never changes the PCM stream.
function showLevel(s, data) {
  const samples = new Int16Array(data)
  for (let i=0; i<samples.length; i++) s.peak = Math.max(s.peak,Math.abs(samples[i]))
  if (s.lastAudio - s.lastMeter < 100) return
  $('level').value = Math.max(0,1 + Math.log10(Math.max(1,s.peak)/32768)/3)
  s.peak = 0
  s.lastMeter = s.lastAudio
}

async function start() {
  if (current) return
  const s = {aliases:new Map(),langs:[$('left').value,$('right').value], cards:new Map(), partial:new Map(), cleared:-1}
  s.shared = $('shared').checked
  s.check = s.shared && $('soundTest').checked
  s.gpu = !s.check && !!$('gpu')?.checked
  s.auto = s.gpu && $('compute')?.value === 'auto'
  if (!demo && !s.shared && $('compare').checked && !trial) trial = {mode:$('noise').value,scores:[]}
  if (trial?.scores.length === 2) return
  s.noise = trial && !trial.scores.length ? 'off' : $('noise').value
  if (s.check && s.noise === 'ai') s.noise = 'off'
  s.id = 1
  current = s
  $('report').hidden = true
  const fail = msg => { if (current === s) finish('Unterbrochen', msg) }
  const useMic = s.check || !demo || $('micCheck').checked
  status(useMic ? 'Mikrofon freigeben' : 'Startet')
  let rate = 48000
  try {
    if (useMic) {
      if (!navigator.mediaDevices?.getUserMedia || !window.AudioWorkletNode)
        return fail('Mikrofon nicht verfügbar. Bitte aktuelles Safari und HTTPS verwenden.')
      s.ctx = new AudioContext()
      const resume = s.ctx.resume()
      const capture = navigator.mediaDevices.getUserMedia(micConstraints(s.noise)).then(media => {
        if (current !== s) return stopMedia(media)
        s.media = media
        if (s.gpu) {
          showWarmup(s)
          keepScreenOn(s)
        }
        s.startup = setTimeout(() => fail(s.gpu ? 'GPU-Start dauert zu lange. Bitte später erneut versuchen.' : 'Audio startet nicht. Bitte Mikrofon erneut freigeben.'), s.gpu ? 275000 : 12000)
        const track = media.getAudioTracks()[0]
        watchInput(s,track)
        track.onended = track.onmute = () => fail('Das Gerät hat das Mikrofon unterbrochen. Bitte entsperren und erneut starten.')
        status(s.auto ? 'Gerät wird geprüft …' : s.gpu ? 'Modal GPU startet …' : 'Startet')
      })
      await Promise.all([resume, capture, s.ctx.audioWorklet.addModule('/web/pcm.js')])
      if (current !== s) return
      rate = s.ctx.sampleRate
      if (rate < 8000 || rate > 96000 || rate % 50) return fail('Abtastrate wird nicht unterstützt.')
      s.ctx.onstatechange = () => { if (s.ctx.state !== 'running') fail('Der Browser hat die Tonverarbeitung angehalten. Bitte die Seite öffnen und neu starten.') }
    }
    const url = new URL('/stream',location.href)
    url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    url.search = new URLSearchParams({a:s.langs[0], b:s.langs[1], rate,mode:document.body.dataset.mode})
    if (s.gpu) url.searchParams.set('gpu','1')
    if (s.auto) {
      const choice=await chooseDevice(s)
      if (current!==s) return
      if (choice) {
        url.searchParams.set('device',choice.engine)
        s.computeMS=Math.ceil(choice.ms)
        status('Gerät bereit · '+s.computeMS+' ms für 800 ms Ton')
      } else status('Gerätetest nicht bestanden · Modal startet')
    }
    url.searchParams.set('noise',s.noise)
    if (s.shared) {
      url.searchParams.set('shared','1')
      if (s.check) url.searchParams.set('check','1')
      if (!useMic) url.searchParams.set('listen','1')
    }
    const ws = s.ws = new WebSocket(url)
    ws.binaryType='arraybuffer'
    let last = performance.now()
    const warmingUp = () => s.gpu && !s.ready
    ws.onopen = () => {
      if (current !== s) return
      last = performance.now()
      if (warmingUp()) $('connection').textContent = 'Server verbunden'
    }
    s.timer = setInterval(() => {
      if (current !== s) return
      if (s.ready && useMic && !s.muted && performance.now() - s.lastAudio > 3500)
        return fail('Kein Mikrofonsignal. Bitte neu starten und das Mikrofon erneut erlauben.')
      const silence = performance.now() - last
      // No audio is sent during GPU startup. Keep the live audio cutoff strict.
      if (warmingUp()) {
        if (silence > 30000) return fail('Beim GPU-Start kam 30 Sekunden lang keine Antwort von Zweiklang. Bitte die Verbindung prüfen und neu starten.')
        if (silence > 7000) $('connection').textContent = 'Warte auf Serverantwort …'
      } else if (silence > 7000) return fail(noReply)
      updateClock(s,{})
      if (silence > 3000 && ws.readyState === WebSocket.OPEN) ws.send('{"Type":"ping"}')
    },2000)
    ws.onerror = ws.onclose = () => fail(warmingUp()
      ? 'Die Verbindung zum Zweiklang-Server wurde während des GPU-Starts geschlossen. Bitte neu starten.'
      : 'Verbindung beendet. Neu starten oder Seite zum Anmelden neu laden. Mikrofon ggf. erneut erlauben.')
    ws.onmessage = ({data}) => {
      if (current !== s) return
      last = performance.now()
      if (data instanceof ArrayBuffer) return deviceBlock(s,data)
      const m = JSON.parse(data)
      if (m.Type==='switching') {
        stopDevice(s)
        $('state').textContent='Wechsel zu Modal'
        $('status').classList.remove('on')
        $('signal').hidden=true
        $('feedback').textContent=m.Text
        $('feedback').hidden=false
        return
      }
      if (m.Type==='switched') {
        s.device=m.GPUName
        $('status').classList.add('on')
        $('state').textContent=(s.shared?'Tisch live':'Live')+' · '+s.device
        $('signal').hidden=s.shared
        $('feedback').hidden=true
        return
      }
      if (warmingUp() && m.Type === 'alive') {
        $('connection').textContent = 'Server verbunden'
        if (m.GPUName) $('state').textContent = m.GPUName + ' · Spracherkennung startet'
      }
      replyToHeartbeat(ws,m)
      if (m.Seconds) updateClock(s,m)
      if (m.Report?.Total) s.report = m.Report
      if (m.Type === 'invite') return invitation(s,m)
      if (m.Type === 'roster') return renderRoster(s,m)
      if (m.Type === 'denied') {
        const error = $('request-' + m.ID)?.querySelector('small')
        if (error) error.textContent = 'Code prüfen oder neu beitreten.'
        return
      }
      if (m.Type === 'error') return fail(m.Text)
      if (m.Type === 'ready') {
        if (s.ready) return
        clearTimeout(s.startup)
        clearInterval(s.waitTimer)
        s.ready = true
        if (!s.gpu) keepScreenOn(s)
        if (s.shared) {
          initDesk(s)
          command('host',{Name:$('hostName').value.trim() || 'Gastgeber'})
        }
        if (useMic) {
          s.lastAudio = performance.now()
          s.lastMeter = s.lastAudio
          s.peak = $('level').value = 0
          try {
            const node = s.node = new AudioWorkletNode(s.ctx,'pcm',{channelCount:1,channelCountMode:'explicit'})
            node.onprocessorerror = () => fail('Audiofehler. Bitte neu starten.')
            node.port.onmessage = ({data}) => {
              if (current !== s || s.muted || ws.readyState !== WebSocket.OPEN) return
              if (performance.now() - s.lastAudio > 3500) return fail("Tonverarbeitung unterbrochen. Bitte neu starten.")
              s.lastAudio = performance.now()
              if (performance.now() - last > 6500) return fail(noReply)
              if (ws.bufferedAmount > rate+(s.worker?102404:0)) return fail('Der Ton staut sich beim Senden. Bitte mit stabilerer Verbindung neu starten.')
              ws.send(data)
              checkInput(s,data)
              if (!s.shared) showLevel(s,data)
            }
            connectInput(s,node)
          } catch { return fail('Audio konnte nicht gestartet werden. Bitte erneut freigeben.') }
        }
        s.device = m.GPUName
        const gpuState = (s.shared ? 'Tisch live' : 'Live') + ' · ' + (m.GPUName || 'Modal GPU') + (s.computeMS?' · '+s.computeMS+' ms/800 ms':'')
        status(s.check ? 'Mikrofontest' : demo ? 'Demo läuft' : s.gpu ? gpuState : s.shared ? 'Tisch live' : 'Live')
      }
      if (['segment','partial','dismiss'].includes(m.Type)) show(s,m)
    }
  } catch (e) {
    fail(e.name === 'NotAllowedError' ? permission : 'Start fehlgeschlagen. Mikrofon und Verbindung prüfen, dann erneut starten.')
  }
}
$('start').onclick = start
