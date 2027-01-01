const assert=require('node:assert/strict')
const {JSDOM}=require('jsdom')
const fs=require('node:fs')
const path=require('node:path')
const source=fs.readFileSync(path.resolve(__dirname,'../app/assets/media.js'),'utf8')
const w=new JSDOM('<main class="workbench"></main>',{url:'http://gateway.test/mirror',runScripts:'outside-only'}).window
const tick=()=>new Promise(r=>setTimeout(r,5))
let reads=0
let response={area:'quality',values:{},fields:[{name:'SG_RTC_LAN_IP',default:'192.168.3.9'}]}
w.fetch=async (url,init)=>{
  assert.equal(url,'/api/admin/video/runtime?area=quality')
  assert.equal(init.credentials,'same-origin')
  assert.equal(init.redirect,'error')
  reads++
  return {ok:true,json:async()=>response}
}
class PC extends w.EventTarget {
  constructor(){super();this.connectionState='connected'}
  async getStats(){
    return new Map([['transport',{type:'transport',selectedCandidatePairId:'chosen'}],
      ['chosen',{localCandidateId:'l',remoteCandidateId:'r'}],
      ['l',{candidateType:'host'}],['r',{candidateType:this.type || 'srflx'}]])
  }
}
w.RTCPeerConnection=PC
async function run(){
  const check=w.eval(source)
  check(false,true)
  await tick()
  assert.equal(reads,0)
  const pc=new w.RTCPeerConnection()
  pc.remoteDescription={sdp:'a=candidate:1 1 udp 2 203.0.113.4 15001 typ srflx raddr 0.0.0.0 rport 9\r\na=candidate:2 1 udp 3 192.168.3.77 15001 typ srflx raddr 0.0.0.0 rport 9\r\n'}
  pc.dispatchEvent(new w.Event('signalingstatechange'))
  assert.equal(check(false,false).hint,'192.168.3.77')
  const main=w.document.querySelector('main')
  main.innerHTML='<a class="admin-link" href="/admin"></a><article class="tile playing"><div class="screen"><video aria-hidden="false"></video></div></article>'
  w.document.querySelector('video').srcObject={getVideoTracks:()=>[{}]}
  check(false,true)
  await tick()
  assert.equal(reads,1)
  assert.equal(check(false,false).hint,'192.168.3.9')
  assert.equal(check(false,false).media,'p2p')
  await tick()
  pc.type='relay'
  check(false,false)
  await tick()
  assert.equal(check(false,false).media,'turn')
  response.values.SG_RTC_LAN_IP='10.42.0.9'
  check(false,true)
  await tick()
  assert.equal(check(false,false).hint,'10.42.0.9')
  response.values.SG_RTC_LAN_IP='http://example.org'
  check(false,true)
  await tick()
  assert.notEqual(check(false,false).hint,'http://example.org')
  assert.deepEqual(Object.keys(check(false,false)).sort(),['admin','busy','device','hint','media'])
  w.RedawnClient={api:1,admin:true}
  let route
  w.fetch=async url=>{route=url;return {ok:true,json:async()=>({gate:1,ok:true,lan_ip:'192.168.55.1'})}}
  check(false,true)
  await tick()
  assert.equal(route,'/api/access-status?client=route')
  assert.equal(check(false,false).hint,'192.168.55.1')
  w.close()
  console.log('discovery & ICE passed')
}
run().catch(e=>{console.error(e);process.exitCode=1})
