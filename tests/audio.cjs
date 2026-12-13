const test = require('node:test')
const assert = require('node:assert/strict')
const vm = require('node:vm')
const fs = require('node:fs')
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
