// The browser mixes to one channel before this processor. Keep leftover
// samples between render quanta. Wire format is signed 16-bit little-endian.
class PCM extends AudioWorkletProcessor {
  constructor() {
    super()
    this.size = sampleRate / 50
    this.frame = new DataView(new ArrayBuffer(this.size * 2))
    this.index = 0
  }
  process(inputs) {
    const mono = inputs[0][0]
    if (!mono) return true
    for (const sample of mono) {
      const v = Math.max(-1, Math.min(1, sample))
      this.frame.setInt16(this.index * 2, Math.round(v * (v < 0 ? 32768 : 32767)), true)
      if (++this.index === this.size) {
        const buffer = this.frame.buffer
        this.port.postMessage(buffer, [buffer])
        this.frame = new DataView(new ArrayBuffer(this.size * 2))
        this.index = 0
      }
    }
    return true // Outputs remain silent.
  }
}
registerProcessor('pcm', PCM)
