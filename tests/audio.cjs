const test = require('node:test')
const assert = require('node:assert/strict')
const vm = require('node:vm')
const fs = require('node:fs')
const noise = vm.runInNewContext(fs.readFileSync('web/noise.js','utf8') +
  '\n;({InputLevels,micConstraints,phraseScore,trialPhrase,invitationNoise,watchInput})', {$:()=>({})})
test('guest filter selection and browser fallback', () => {
  for (const prefix of ['test-off-', 'gpu-off-', 'off-'])
    assert.equal(noise.invitationNoise(prefix+'abc'),'off')
  assert.equal(noise.invitationNoise('gpu-ai-abc'),'ai')
  assert.equal(noise.invitationNoise('gpu-abc'),'standard')
  assert.equal(noise.invitationNoise('test-abc'),'standard')
  for (const mode of ['standard','ai','off']) {
    for (const enabled of [true,false,undefined]) {
      const s = {noise:mode,ctx:{createBiquadFilter:()=>({frequency:{},Q:{}})}}
      noise.watchInput(s,{getSettings:()=>({noiseSuppression:enabled})})
      assert.equal(s.highpass?.frequency.value,mode === 'standard' && !enabled ? 85 : undefined)
    }
  }
})
test('filter requests and transcript comparison', () => {
  for (const mode of ['standard','ai','off'])
    assert.equal(noise.micConstraints(mode).audio.noiseSuppression.ideal,mode==='standard')
  assert.equal(noise.phraseScore(noise.trialPhrase.toUpperCase()),100)
  assert.equal(noise.phraseScore(''),0)
  assert(noise.phraseScore(noise.trialPhrase+' extra')<100)
})
test('warn about sustained quiet input and clipping, then recover', () => {
  const levels = new noise.InputLevels()
  function play(value,frames) {
    const data = new Int16Array(320).fill(value).buffer
    let msg
    for (let i=0;i<frames;i++) msg=levels.push(data)
    return msg
  }
  assert.equal(play(0,120),'')
  assert.equal(play(120,90),'')
  assert.match(play(120,10),/leises/)
  assert.equal(play(2400,10),'')
  assert.match(play(-32768,10),/Verzerrungen/)
  assert.equal(play(1200,110),'')
})
for (const sampleRate of [16000,44100,48000,96000]) {
  test('PCM16 LE 20 ms at ' + sampleRate, () => {
    let Audio
    const frames = []
    vm.runInNewContext(fs.readFileSync('web/pcm.js','utf8'), {
      AudioWorkletProcessor:class {}, sampleRate,
      registerProcessor(name, processor) { assert.equal(name,'pcm'); Audio = processor }
    })
    const node = new Audio()
    node.port = {postMessage:buffer => frames.push(Buffer.from(buffer))}
    const samples = new Float32Array(sampleRate / 5)
    samples.set([-2,-1,0,1,2])
    for (let i=0;i<samples.length;i+=128) node.process([[samples.subarray(i,i+128)]])
    assert.equal(frames.length,10)
    for (const f of frames) assert.equal(f.length,2*sampleRate/50)
    assert.deepEqual([...frames[0].subarray(0,10)],[0,128,0,128,0,0,255,127,255,127])
  })
}
