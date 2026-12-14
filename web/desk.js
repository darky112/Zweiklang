'use strict'
// Shared host/guest controls.
// Both scripts load after parsing. Resolve the page-specific language list
// only once its own script has initialized it.
function initReading(names) {
  const list = $('history')
  const panel = document.querySelector('.transcript')
  const reading = $('reading')
  for (const [code,name] of names) reading.add(new Option('Nur ' + name,code))
  const change = fn => {
    const follow = nearLatest()
    fn()
    if (follow) jumpToLatest()
    else updateJump()
  }
  reading.onchange = () => change(() => {
    for (const card of list.children) filterCard(card)
  })
  for (const [id,delta] of [['smaller',-1],['larger',1]]) {
    $(id).onclick = () => change(() => {
      const size = Number(panel.dataset.size || 0) + delta
      panel.dataset.size = size
      $('smaller').disabled = size === 0
      $('larger').disabled = size === 2
    })
  }
  $('latest').onclick = jumpToLatest
  list.addEventListener('scroll',updateJump,{passive:true})
  window.addEventListener('resize',updateJump)
}

function filterCard(card) {
  // Keep the original visible on unresolved cards so errors can be corrected.
  const language = $('reading').value
  const lines = [...card.querySelectorAll('p[lang]')]
  const selected = lines.length === 2 && lines.find(el => el.lang === language)
  for (const line of lines) {
    line.hidden = !!selected && line !== selected
    line.classList.toggle('focused',line === selected)
  }
}

function nearLatest() {
  const list = $('history')
  return list.scrollHeight - list.scrollTop - list.clientHeight < 48
}
function updateJump() { $('latest').hidden = nearLatest() }
function jumpToLatest() {
  const list = $('history')
  list.scrollTop = list.scrollHeight
  $('latest').hidden = true
}
// Hidden tabs can throttle timers. Reply directly to the server's heartbeat.
function replyToHeartbeat(ws,m) {
  if (m.Type === 'alive' && ws.readyState === WebSocket.OPEN) ws.send('{"Type":"ping"}')
}

async function keepScreenOn(s) {
  if (!navigator.wakeLock || document.hidden || s.lockPending || (s.lock && !s.lock.released)) return
  s.lockPending = true
  try {
    const lock = await navigator.wakeLock.request('screen')
    if (current === s && !document.hidden) s.lock = lock
    else await lock.release()
  } catch { /* A screen lock is optional, especially in low power mode. */ }
  finally { s.lockPending = false }
}

// Visibility alone does not mean that capture or the socket was interrupted.
// Never reopen a microphone or reconnect a stopped session here.
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && current && (current.ready || current.gpu)) keepScreenOn(current)
})

function command(Type, fields = {}) {
  if (current?.ready && current.ws.readyState === WebSocket.OPEN)
    current.ws.send(JSON.stringify({Type,...fields}))
}

function initDesk(s) {
  $('mute').hidden = !s.media
  $('mute').textContent = 'Stumm'
  $('mute').setAttribute('aria-pressed','false')
  $('mute').onclick = () => {
    if (s !== current || !s.media || !s.ready) return
    s.muted = !s.muted
    $('audioWarning').hidden = true
    s.levels = new InputLevels()
    s.lastAudio = performance.now()
    for (const track of s.media.getAudioTracks()) track.enabled = !s.muted
    command(s.muted ? 'mute' : 'unmute')
    $('mic').textContent = s.muted ? 'Stumm' : 'Mikrofon aktiv'
    $('mute').textContent = s.muted ? 'Mikro an' : 'Stumm'
    $('mute').setAttribute('aria-pressed',String(s.muted))
  }
  if (!s.check) $('readOptions').hidden = false
  document.querySelector('.transcript').hidden = s.check
  if ($('proof')) $('proof').hidden = true
}

function clearDesk() {
  $('timeLeft').textContent = ''
  $('mute').hidden = $('roster').hidden = true
  $('mute').onclick = null
  $('people').replaceChildren()
  document.querySelector('.transcript').hidden = false
  if ($('proof')) {
    $('digits').textContent = ''
    $('proof').hidden = true
  } else {
    $('requests').replaceChildren()
    $('qr').removeAttribute('src')
    $('copyLink').onclick = null
    $('invite').open = true
  }
}

function updateClock(s, m) {
  if (m.Seconds) s.until = performance.now() + m.Seconds * 1000
  if (!s.until) return
  const sec = Math.max(0,Math.ceil((s.until - performance.now()) / 1000))
  $('timeLeft').textContent = 'Noch ' + Math.floor(sec / 60) + ' min ' + String(sec % 60).padStart(2,'0') + ' s'
}

function invitation(s,m) {
  $('invite').hidden = !m.Link
  if (!m.Link) $('qr').removeAttribute('src')
  else $('qr').src = m.Image
  $('copyLink').textContent = 'Link kopieren'
  $('copyLink').onclick = async () => {
    try {
      await navigator.clipboard.writeText(m.Link)
      if (s === current) $('copyLink').textContent = 'Kopiert'
    } catch { $('copyLink').textContent = 'Bitte QR-Code scannen' }
  }
}

function requestRow(p) {
  const form = document.createElement('form')
  form.id = 'request-' + p.ID
  const label = element('label','',p.Name + ' · Code vom Gastgerät')
  const digits = document.createElement('input')
  digits.id = label.htmlFor = 'code-' + p.ID
  digits.inputMode = 'numeric'
  digits.pattern = '[0-9]{4}'
  digits.placeholder = '0000'
  digits.autocomplete = 'off'
  digits.maxLength = 4
  digits.required = true
  const allow = element('button','','Zulassen')
  const remove = element('button','link','Ablehnen')
  remove.type = 'button'
  remove.onclick = () => command('remove',{ID:p.ID})
  form.onsubmit = e => {
    e.preventDefault()
    command('allow',{ID:p.ID,Code:digits.value})
  }
  const error = element('small','','')
  error.setAttribute('role','alert')
  form.append(label,digits,allow,remove,error)
  return form
}

// Keep controls mounted when the quality/level changes, including while typing.
function renderRoster(s,m) {
  const ids = new Set()
  for (const p of m.People) {
    if (!p.Approved) {
      ids.add('request-' + p.ID)
      if (!$('request-' + p.ID)) $('requests').append(requestRow(p))
      continue
    }
    const key = 'seat-' + p.ID
    ids.add(key)
    let li = $(key)
    if (!li) {
      li = element('li','','')
      li.id = key
      li.append(element('span','',''),element('small','',''))
      if (s.check && p.Mic) {
        const level = document.createElement('meter')
        level.max = 100
        level.setAttribute('aria-label','Mikrofonpegel')
        li.append(level)
      }
      if (s.shared && p.ID !== 1) {
        const remove = element('button','link','Entfernen')
        remove.onclick = () => command('remove',{ID:p.ID})
        li.append(remove)
      }
      $('people').append(li)
    }
    li.classList.toggle('speaking',m.Active === p.ID && !p.Muted)
    li.classList.toggle('self',p.ID === s.id)
    li.firstChild.textContent = p.Name + (p.ID === s.id ? ' (du)' : '')
    li.children[1].textContent = !p.Mic ? 'Liest mit' : p.Muted ? 'Stumm' :
      (m.Active === p.ID ? 'Gewählt' : 'Mikrofon') + ' · ' + p.Quality + ' %'
    if (li.querySelector('meter')) li.querySelector('meter').value = p.Level
  }
  for (const el of document.querySelectorAll('#people > li,#requests > form'))
    if (!ids.has(el.id)) el.remove()
  $('roster').hidden = false
  if (s.shared) {
    $('lock').textContent = m.Locked ? 'Wieder öffnen' : 'Tisch sperren'
    $('lock').onclick = () => command(m.Locked ? 'unlock' : 'lock')
  } else $('locked').hidden = !m.Locked
}
