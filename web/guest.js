// Guest page: join a shared table via invitation link, read the transcript
// and optionally speak through this phone's microphone after approval.
const $ = id => document.getElementById(id)
const mode = document.body.dataset.mode
const pairs = Array.from($('pairs').content.children, el => el.dataset)
const names = new Map()
for (const {a,b,left,right} of pairs) {
  names.set(a,left)
  names.set(b,right)
}
// The token lives only in memory; remove it from the address bar and history.
const token = location.hash.slice(1)
if (location.hash) history.replaceState(null,'',location.pathname)

let current = null
initReading(names)
let joined = false
const soundTest = token.startsWith('test-')
const noise = invitationNoise(token)
if (token.startsWith('gpu-')) {
  $('notice').prepend(element('p','','Der VPS kann deinen Ton zur Stimmtrennung an das Hauptgerät am Tisch oder an Modal im EWR senden. Stimmen können vertauscht werden.'))
}
if (soundTest) {
  $('micCheck').checked = true
  $('notice').textContent = 'Mikrofontest ohne Cloud. Der Server vergleicht die Mikrofone und verwirft den Ton. Zeige deinen Code vor Ort.'
}
const interrupted = 'Verbindung unterbrochen. Bitte erneut beitreten.'
const permission = 'Bitte in Safari unter „Website-Einstellungen“ das Mikrofon erlauben oder ohne Mikrofon beitreten.'

function element(tag, cls, value, lang) {
  const el = document.createElement(tag)
  el.className = cls
  el.textContent = value
  if (lang) el.lang = lang
  return el
}
function validName(s) {
  return s.trim() !== '' && [...s].length <= 24 && /^[\p{L}\p{M}\p{N}\p{P}\p{S} ]+$/u.test(s)
}
function stopMedia(media) { media?.getTracks().forEach(track => track.stop()) }

function status(state, detail = '') {
  $('state').textContent = state
  $('feedback').textContent = detail
  $('feedback').hidden = !detail
  $('mic').textContent = current?.node ? 'Mikrofon aktiv' : current?.media ? 'Mikrofon bereit' : 'Mikrofon aus'
  $('connection').textContent = current?.ready ? 'Am Tisch' : current ? 'Verbindet …' : 'Getrennt'
  $('status').classList.toggle('on', !!current?.ready)
  $('join').hidden = !!current
  $('join').textContent = joined ? 'Erneut beitreten' : 'Beitreten'
  $('join').disabled = !token
  $('leave').hidden = !current
  $('notice').hidden = !!current
  $('name').disabled = $('micCheck').disabled = !!current
}


function retire(card) {
  if (!card) return
  const pending = card.querySelector('.pending')
  if (pending) pending.textContent = 'Ohne Übersetzung beendet'
  card.classList.add('archived')
}

function finish(state, detail = '') {
  resetInput()
  const s = current
  clearDesk()
  current = null // Invalidate all pending permission, socket and worklet callbacks first.
  if (s) {
    clearInterval(s.timer)
    s.lock?.release().catch(() => {})
    if (s.node) s.node.port.onmessage = null
    try { s.source?.disconnect(); s.node?.disconnect() } catch { /* already gone */ }
    stopMedia(s.media)
    s.ctx?.close().catch(() => {})
    if (s.ws) {
      s.ws.onopen = s.ws.onmessage = s.ws.onerror = s.ws.onclose = null
      s.ws.close()
    }
    for (const card of s.cards.values()) retire(card)
    s.partial.clear()
    renderPartial(s)
  }
  $('history').replaceChildren()
  $('latest').hidden = true
  $('readOptions').hidden = true
  $('roster').hidden = true
  $('empty').hidden = $('history').children.length > 0
  status(state, detail)
}

function renderPartial(s) {
  const lines = [...s.partial.values()].sort((a,b) => a.ID-b.ID)
  $('partial').replaceChildren(...lines.map(m =>
    element('div','', (m.Speaker ? m.Speaker + ' · ' : '') + m.Text + ' …',m.Lang)))
  $('partial').hidden = lines.length === 0
}

function show(s, m) {
  $('empty').hidden = true
  if (m.Type === 'partial') {
    s.partial.set(m.Track,m)
    return renderPartial(s)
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
  const who = (m.Microphone ? ' · Mikrofon ' + m.Microphone : '') +
    (m.Speaker && (!m.Microphone || m.Track) ? ' · ' + (mode === 'demo' ? 'Demo ' : 'Stimme ') + m.Speaker : '')
  const label = m.Lang ? (names.get(m.Lang) || m.Lang) + ' → ' + (names.get(m.Target) || m.Target) : 'Sprache unklar'
  card.replaceChildren(element('small','direction',label + who),
    element('p','original',m.Text,m.Lang),
    element('p',m.Translation ? 'translation' : 'pending',
      m.Translation || (m.Failed ? 'Übersetzung fehlgeschlagen' : m.Lang ? 'Übersetze …' : 'Sprache wird am Hauptgerät gewählt'),
      m.Translation && m.Target))
  filterCard(card)
  if (nearEnd) jumpToLatest()
  else updateJump()
}


function ready(s, ws, rate) {
  if (s.ready) return
  s.ready = true
  keepScreenOn(s)
  if (s.useMic) {
    try {
      s.lastAudio = performance.now()
      const node = s.node = new AudioWorkletNode(s.ctx,'pcm',{channelCount:1,channelCountMode:'explicit'})
      node.onprocessorerror = () => s.fail('Audiofehler. Bitte erneut beitreten.')
      node.port.onmessage = ({data}) => {
        if (current !== s || s.muted || ws.readyState !== WebSocket.OPEN) return
        if (performance.now() - s.lastAudio > 3500) return s.fail("Tonverarbeitung unterbrochen. Bitte erneut beitreten.")
        s.lastAudio = performance.now()
        if (ws.bufferedAmount > rate || performance.now() - s.last > 6500) return s.fail(interrupted)
        ws.send(data)
        checkInput(s,data)
      }
      connectInput(s,node)
    } catch { return s.fail('Audio konnte nicht gestartet werden. Bitte erneut beitreten.') }
  }
  initDesk(s)
  status(s.check ? 'Mikrofontest' : 'Am Tisch')
}

async function join() {
  if (current || !token) return
  const name = $('name').value.trim()
  if (!validName(name)) return status('Bereit','Bitte einen Namen mit höchstens 24 Zeichen eingeben.')
  const useMic = $('micCheck').checked
  const s = {noise,check:soundTest,cards:new Map(), partial:new Map(), useMic, last:performance.now()}
  current = s
  joined = true
  const fail = s.fail = (msg = interrupted) => { if (current === s) finish('Getrennt',msg) }
  status(useMic ? 'Mikrofon freigeben' : 'Verbindet')
  let rate = 48000
  try {
    if (useMic) {
      if (!navigator.mediaDevices?.getUserMedia || !window.AudioWorkletNode)
        return fail('Mikrofon nicht verfügbar. Ohne Mikrofon beitreten oder aktuelles Safari mit HTTPS verwenden.')
      // Ask for the microphone inside the click; audio flows only after approval.
      s.ctx = new AudioContext()
      const resume = s.ctx.resume()
      const capture = navigator.mediaDevices.getUserMedia(micConstraints(s.noise)).then(media => {
        if (current !== s) return stopMedia(media)
        s.media = media
        const track = media.getAudioTracks()[0]
        watchInput(s,track)
        track.onended = track.onmute = () => fail('Mikrofon unterbrochen. Bitte erneut beitreten.')
      })
      await Promise.all([resume, capture, s.ctx.audioWorklet.addModule('/web/pcm.js')])
      if (current !== s) return
      rate = s.ctx.sampleRate
      if (rate < 8000 || rate > 96000 || rate % 50) return fail('Abtastrate wird nicht unterstützt. Bitte ohne Mikrofon beitreten.')
      s.ctx.onstatechange = () => { if (s.ctx.state !== 'running') fail('Audio unterbrochen. Bitte erneut beitreten.') }
      status('Verbindet')
    }
    const p = pairs[0]
    const url = new URL('/guest',location.href)
    url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    url.search = new URLSearchParams({a:p.a, b:p.b, rate, mode})
    const ws = s.ws = new WebSocket(url)
    s.last = performance.now()
    ws.onopen = () => {
      s.last = performance.now()
      ws.send(JSON.stringify({Token:token, Name:name, Mic:useMic}))
    }
    s.timer = setInterval(() => {
      if (current !== s) return
      const now = performance.now()
      if (s.node && !s.muted && now - s.lastAudio > 3500) return fail('Kein Mikrofonsignal. Bitte erneut beitreten.')
      if (now - s.last > 7000) return fail()
      updateClock(s,{})
      if (now - s.last > 3000 && ws.readyState === WebSocket.OPEN) ws.send('{"Type":"ping"}')
    },2000)
    ws.onerror = ws.onclose = () => fail('Verbindung beendet. Bitte erneut beitreten oder den QR-Code neu scannen.')
    ws.onmessage = ({data}) => {
      if (current !== s) return
      s.last = performance.now()
      let m
      try { m = JSON.parse(data) } catch { return }
      replyToHeartbeat(ws,m)
      if (m.Seconds) updateClock(s,m)
      switch (m.Type) {
        case 'switching':
        case 'switched':
          status(m.Type==='switching'?'Wechsel zu Modal':'Am Tisch',m.Text)
          if (s.muted) $('mic').textContent='Stumm'
          return
        case 'error': return finish('Abgelehnt',m.Text)
        case 'ended': return finish('Beendet',m.Text)
        case 'waiting':
          s.id = m.ID
          $('proof').hidden = false
          $('digits').textContent = m.Text
          return status('Wartet auf Freigabe')
        case 'ready': return ready(s,ws,rate)
        case 'roster': return renderRoster(s,m)
        case 'dismiss':
        case 'partial':
        case 'segment': return show(s,m)
      }
    }
  } catch (e) {
    fail(e.name === 'NotAllowedError' ? permission : 'Beitritt fehlgeschlagen. Mikrofon und Verbindung prüfen, dann erneut versuchen.')
  }
}

$('join').onclick = join
$('name').onkeydown = e => { if (e.key === 'Enter') join() }
$('leave').onclick = () => finish('Verlassen')
function interrupt() { if (current) finish('Getrennt',interrupted) }
window.addEventListener('offline',interrupt)
window.addEventListener('pagehide',() => { interrupt(); $('history').replaceChildren() })
if (token) status('Bereit')
else { status('Kein Einladungslink','Bitte den QR-Code am Hauptgerät scannen.') }
