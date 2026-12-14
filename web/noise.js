'use strict'

function invitationNoise(token) {
  if (token.startsWith('gpu-ai-')) return 'ai'
  return /^(?:(?:gpu|test)-)?off-/.test(token) ? 'off' : 'standard'
}

function micConstraints(mode) {
  return {audio:{channelCount:1,noiseSuppression:{ideal:mode === 'standard'}},video:false}
}

function watchInput(s,track) {
  const browser = track.getSettings?.().noiseSuppression
  const label = browser === undefined ? 'Browserfilter unbekannt' : browser ? 'Browserfilter aktiv' : 'Browserfilter aus'
  s.filterLabel = s.noise === 'ai' ? 'KI · Modal + ' + label :
    (s.noise === 'off' ? 'Aus' : 'Standard') + ' · ' + label
  // A browser may ignore the requested constraint. Provide a modest rumble
  // filter only for Standard when suppression cannot be confirmed.
  if (s.noise === 'standard' && browser !== true) {
    s.highpass = s.ctx.createBiquadFilter()
    s.highpass.type = 'highpass'
    s.highpass.frequency.value = 85
    s.highpass.Q.value = -3
    s.filterLabel += ' · Hochpass 85 Hz'
  }
  s.levels = new InputLevels()
  $('appliedNoise').textContent = s.filterLabel
  $('appliedNoise').hidden = false
}

function connectInput(s,node) {
  s.source = s.ctx.createMediaStreamSource(s.media)
  const input = s.highpass ? s.source.connect(s.highpass) : s.source
  input.connect(node).connect(s.ctx.destination)
}

// Evaluate 200 ms intervals. Require repeated near-full-scale samples for
// clipping and sustained weak, nonzero input for the low-level hint.
class InputLevels {
  constructor() {
    this.frames = this.squares = this.count = this.clip = this.weak = this.hold = 0
  }
  push(data) {
    const pcm = new Int16Array(data)
    for (let i=0;i<pcm.length;i++) {
      const v = pcm[i]
      this.squares += v*v
      if (Math.abs(v) >= 32500) this.clip++
    }
    this.count += pcm.length
    if (++this.frames < 10) return
    const rms = Math.sqrt(this.squares / this.count)
    const clipped = this.clip >= this.count * 0.001
    this.frames = this.squares = this.count = this.clip = 0
    this.weak = rms >= 10 && rms < 260 ? this.weak+1 : 0
    if (clipped) {
      this.hold = 10
    }
    if (this.hold > 0) {
      this.hold--
      return 'Pegel sehr hoch. Bei Verzerrungen das Mikrofon etwas weiter weglegen.'
    }
    if (this.weak >= 10) {
      return 'Sehr leises Signal. Wenn jemand spricht, das Mikrofon näher heranlegen.'
    }
    return ''
  }
}

function checkInput(s,data) {
  const warning = s.levels.push(data)
  if (warning === undefined) return
  const el = $('audioWarning')
  if (el.textContent !== warning) el.textContent = warning
  el.hidden = !warning
}

function resetInput() {
  for (const id of ['audioWarning','appliedNoise']) {
    $(id).hidden = true
    $(id).textContent = ''
  }
}

const trialPhrase = 'Am Bahnhof treffen wir uns morgen mit meiner Schwester und fahren gemeinsam zum Markt.'

// Word-level edit distance, capped to the reference length for display.
function phraseScore(text) {
  const words = s => s.toLowerCase().match(/[\p{L}\p{N}]+/gu) || []
  const ref = words(trialPhrase)
  const row = Array.from({length:ref.length+1},(_,i) => i)
  for (const w of words(text)) {
    let prev = row[0]++
    for (let j=1;j<=ref.length;j++) {
      const old = row[j]
      row[j] = Math.min(row[j-1]+1,old+1,prev+Number(w!==ref[j-1]))
      prev = old
    }
  }
  return Math.round(100*Math.max(0,1-row[ref.length]/ref.length))
}
