'use strict'
// Browser-only harmonic separation. 16 kHz, 800 ms blocks, 400 ms
// lookahead, matching the timing and interleaving of the Modal worker.
const N=1024, H=256, BLOCK=12800, HALF=6400, FRAMES=BLOCK/H+3
const BINS=192, PITCHES=104, HZ=16000/N
const cos=new Float32Array(N), sin=new Float32Array(N), win=new Float32Array(N)
const reverse=new Uint16Array(N)
for(let i=0;i<N;i++) {
  cos[i]=Math.cos(2*Math.PI*i/N)
  sin[i]=Math.sin(2*Math.PI*i/N)
  win[i]=Math.sqrt((1-cos[i])/4)
  for(let j=0;j<10;j++) reverse[i]|=((i>>j)&1)<<(9-j)
}
function fft(r,q,inverse=false) {
  for(let i=0;i<N;i++) {
    const j=reverse[i]
    if(j<=i) continue
    let x=r[j];r[j]=r[i];r[i]=x
    x=q[j];q[j]=q[i];q[i]=x
  }
  for(let half=1;half<N;half*=2) {
    for(let i=0;i<N;i+=2*half) for(let j=0;j<half;j++) {
      const a=i+j,b=a+half,k=j*N/(2*half)
      const s=inverse?sin[k]:-sin[k]
      const x=r[b]*cos[k]-q[b]*s,y=r[b]*s+q[b]*cos[k]
      r[b]=r[a]-x;q[b]=q[a]-y;r[a]+=x;q[a]+=y
    }
  }
}

const pitch=i=>75+3*i
const templates=new Float32Array(PITCHES*BINS)
for(let p=0;p<PITCHES;p++) for(let b=1;b<BINS;b++) {
  const harmonic=Math.round(b*HZ/pitch(p))
  if(harmonic>0 && harmonic<=14) {
    const distance=Math.abs(b-harmonic*pitch(p)/HZ)
    templates[p*BINS+b]=Math.max(0,1-distance/1.65)/Math.sqrt(harmonic)
  }
}
function cpuScores(power) {
  const scores=new Float32Array(FRAMES*PITCHES)
  for(let t=0;t<FRAMES;t++) for(let p=0;p<PITCHES;p++) {
    let v=0
    for(let b=0;b<BINS;b++) v+=power[t*BINS+b]*templates[p*BINS+b]
    scores[t*PITCHES+p]=v
  }
  return scores
}

// The GPU evaluates the same bank of harmonic templates in parallel.
// The timed probe includes upload, dispatch, readback and synthesis.
async function gpuScorer() {
  const adapter=await navigator.gpu?.requestAdapter()
  if(!adapter) return null
  const d=await adapter.requestDevice()
  let lost=false
  d.lost.then(()=>{lost=true})
  d.onuncapturederror=()=>{lost=true}
  const shader=d.createShaderModule({code:
    '@group(0) @binding(0) var<storage,read> x:array<f32>;'+
    '@group(0) @binding(1) var<storage,read> h:array<f32>;'+
    '@group(0) @binding(2) var<storage,read_write> y:array<f32>;'+
    '@compute @workgroup_size(64) fn main(@builtin(global_invocation_id) gid:vec3<u32>){'+
    'let i=gid.x; if(i>='+FRAMES*PITCHES+'u){return;}'+
    'let t=i/'+PITCHES+'u; let p=i%'+PITCHES+'u; var s=0.0;'+
    'for(var b=0u;b<'+BINS+'u;b++){s+=x[t*'+BINS+'u+b]*h[p*'+BINS+'u+b];} y[i]=s;}'})
  const pipeline=await d.createComputePipelineAsync({layout:'auto',compute:{module:shader,entryPoint:'main'}})
  const U=GPUBufferUsage
  const buf=(size,usage)=>d.createBuffer({size,usage})
  const bytes=4*FRAMES*PITCHES
  const x=buf(4*FRAMES*BINS,U.STORAGE|U.COPY_DST)
  const h=buf(templates.byteLength,U.STORAGE|U.COPY_DST)
  const y=buf(bytes,U.STORAGE|U.COPY_SRC)
  const read=buf(bytes,U.COPY_DST|U.MAP_READ)
  d.queue.writeBuffer(h,0,templates)
  const group=d.createBindGroup({layout:pipeline.getBindGroupLayout(0),entries:
    [x,h,y].map((buffer,binding)=>({binding,resource:{buffer}}))})
  return async power=>{
    if(lost) throw Error()
    d.queue.writeBuffer(x,0,power)
    const enc=d.createCommandEncoder()
    const pass=enc.beginComputePass()
    pass.setPipeline(pipeline);pass.setBindGroup(0,group)
    pass.dispatchWorkgroups(Math.ceil(FRAMES*PITCHES/64));pass.end()
    enc.copyBufferToBuffer(y,0,read,0,bytes)
    d.queue.submit([enc.finish()])
    await read.mapAsync(GPUMapMode.READ)
    const result=new Float32Array(read.getMappedRange().slice(0))
    read.unmap()
    return result
  }
}

class Separator {
  constructor(score) {
    this.score=score
    this.wave=new Float32Array(2*BLOCK)
    this.voices=[0,0,0,0]
    this.primary=0
  }
  assign(power,scores) {
    const peaks=[]
    let strongest=0
    for(let b=4;b<BINS-1;b++) {
      strongest=Math.max(strongest,power[b])
      if(power[b]>power[b-1] && power[b]>=power[b+1]) peaks.push(b)
    }
    const selected=[]
    const free=new Set([0,1,2,3])
    const used=new Set()
    for(let n=0;n<3;n++) {
      let best=-1, top=0
      for(let p=0;p<PITCHES;p++) {
        if(selected.some(v=>Math.abs(v.hz-pitch(p))<pitch(p)*0.12)) continue
        let value=scores[p],hits=0,base=false
        for(const b of peaks) {
          const weight=templates[p*BINS+b]
          if(!weight) continue
          if(used.has(b)) { value-=2*power[b]*weight;continue }
          if(power[b]>strongest*0.14 && weight>0.14) {
            hits++
            if(Math.abs(b*HZ-pitch(p))<8) base=true
          }
        }
        if(!base || hits<2 || value<0.7*strongest) continue
        if(value>top) {top=value;best=p}
      }
      if(best<0) break
      const hz=pitch(best)
      let ch=-1, distance=Infinity
      for(const i of free) {
        const d=this.voices[i]?Math.abs(Math.log(this.voices[i]/hz)):0.32
        if(d<distance) {distance=d;ch=i}
      }
      for(const b of peaks) if(templates[best*BINS+b]>0.1) used.add(b)
      this.voices[ch]=hz
      free.delete(ch)
      selected.push({hz,ch})
    }
    if(selected.length) this.primary=selected[0].ch
    return selected
  }
  async process(pcm) {
    const x=this.wave
    x.copyWithin(0,BLOCK)
    for(let i=0;i<BLOCK;i++) x[BLOCK+i]=pcm[i]/32768
    const real=new Float32Array(FRAMES*N),imag=new Float32Array(FRAMES*N)
    const power=new Float32Array(FRAMES*BINS)
    for(let t=0;t<FRAMES;t++) {
      const r=real.subarray(t*N,(t+1)*N),q=imag.subarray(t*N,(t+1)*N)
      const offset=HALF+(t-3)*H
      for(let i=0;i<N;i++) r[i]=win[i]*x[offset+i]
      fft(r,q)
      for(let b=4;b<BINS;b++) power[t*BINS+b]=Math.sqrt(r[b]*r[b]+q[b]*q[b])
    }
    const scores=await this.score(power)
    const mix=new Float32Array(BLOCK*4)
    const a=new Float32Array(N),c=new Float32Array(N),owner=new Uint8Array(N/2+1)
    for(let t=0;t<FRAMES;t++) {
      const picked=this.assign(power.subarray(t*BINS,(t+1)*BINS),scores.subarray(t*PITCHES,(t+1)*PITCHES))
      const offset=(t-3)*H
      if(picked.length<2) {
        for(let i=Math.max(0,-offset);i<Math.min(N,BLOCK-offset);i++)
          mix[(offset+i)*4+this.primary]+=x[HALF+offset+i]*win[i]*win[i]
        continue
      }
      // Each time-frequency bin belongs to exactly one output.
      for(let b=0;b<=N/2;b++) {
        let best=Infinity
        for(const v of picked) {
          const h=Math.max(1,Math.round(b*HZ/v.hz))
          const distance=Math.abs(b*HZ-h*v.hz)/Math.sqrt(v.hz)
          if(distance<best) {best=distance;owner[b]=v.ch}
        }
      }
      for(const v of picked) {
        for(let i=0;i<N;i++) {
          const use=owner[Math.min(i,N-i)]===v.ch
          a[i]=use?real[t*N+i]:0
          c[i]=use?imag[t*N+i]:0
        }
        fft(a,c,true)
        for(let i=Math.max(0,-offset);i<Math.min(N,BLOCK-offset);i++)
          mix[(offset+i)*4+v.ch]+=a[i]*win[i]/N
      }
    }
    const out=new Int16Array(BLOCK*4)
    for(let i=0;i<out.length;i++) out[i]=Math.max(-32768,Math.min(32767,Math.round(mix[i]*32768)))
    return out
  }
}

function reference() {
  const pcm=new Int16Array(BLOCK)
  for(let i=0;i<BLOCK;i++) {
    for(const f of [109,181,281]) for(let h=1;h<=6;h++)
      pcm[i]+=3000*Math.sin(2*Math.PI*f*h*i/16000)/Math.sqrt(h)
  }
  return pcm
}

async function probe(score) {
  const model=new Separator(score),input=reference(),times=[]
  await model.process(input)
  for(let i=0;i<6;i++) {
    const start=performance.now()
    const out=await model.process(input)
    // Busy outputs alone are insufficient: each fundamental must dominate
    // a different channel. Measure away from the synthetic block boundary.
    const dominant=new Set()
    for (const f of [109,181,281]) {
      const energy=[0,0,0,0]
      for(let j=1000;j<5000;j++) {
        const phase=Math.sin(2*Math.PI*f*(j+HALF)/16000)
        for(let ch=0;ch<4;ch++) energy[ch]+=phase*out[4*j+ch]
      }
      const peak=Math.max(...energy)
      if(peak<3000000 || energy.filter(v=>Math.abs(v)>peak*0.3).length!==1) throw Error()
      dominant.add(energy.indexOf(peak))
    }
    if(dominant.size!==3) throw Error()
    times.push(performance.now()-start)
  }
  return Math.max(...times)
}

let model
self.onmessage=async ({data})=>{
  try {
    if(data==='probe') {
      let best={engine:'cpu',ms:await probe(cpuScores)}, score=cpuScores
      try {
        const gpu=await Promise.race([gpuScorer(),new Promise(resolve=>setTimeout(resolve,1500))])
        if(gpu) {
          const ms=await probe(gpu)
          if(ms<best.ms) {best={engine:'webgpu',ms};score=gpu}
        }
      } catch { /* CPU path already measured */ }
      model=new Separator(score)
      self.postMessage(best)
      return
    }
    const result=await model.process(new Int16Array(data,4))
    const b=new ArrayBuffer(4+result.byteLength)
    new Uint8Array(b,0,4).set(new Uint8Array(data,0,4))
    new Int16Array(b,4).set(result)
    self.postMessage(b,[b])
  } catch {self.postMessage({error:true})}
}
