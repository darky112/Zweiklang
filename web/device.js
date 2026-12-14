'use strict'

// Probe the actual separation worker before opening a paid connection.
// The deadline leaves room for the network and thermal throttling.
function chooseDevice(s) {
  return new Promise(resolve => {
    let worker,done=false
    const timer=setTimeout(()=>finish(null),6500)
    function finish(result) {
      if (done) return
      done=true
      clearTimeout(timer)
      s.abortProbe=null
      if (!result || !['cpu','webgpu'].includes(result.engine) ||
          !Number.isFinite(result.ms) || result.ms<0 || result.ms>320) {
        worker?.terminate()
        resolve(null)
        return
      }
      s.worker=worker
      worker.onmessage=({data})=>{
        if (s.worker!==worker || !s.ready || s.ws?.readyState!==WebSocket.OPEN) return
        if (!(data instanceof ArrayBuffer) || data.byteLength!==102404 || s.ws.bufferedAmount>128000) {
          stopDevice(s)
          return
        }
        s.ws.send(data)
      }
      worker.onerror=()=>stopDevice(s)
      resolve(result)
    }
    s.abortProbe=()=>finish(null)
    try {
      worker=new Worker('/web/separator.js')
      worker.onerror=()=>finish(null)
      worker.onmessage=({data})=>finish(data)
      worker.postMessage('probe')
    } catch { finish(null) }
  })
}

function stopDevice(s) {
  s.abortProbe?.()
  s.worker?.terminate()
  s.worker=null
}

function deviceBlock(s,b) {
  if (s.worker && s.ready && b.byteLength===25604) {
    try { s.worker.postMessage(b,[b]) } catch { stopDevice(s) }
  }
}
