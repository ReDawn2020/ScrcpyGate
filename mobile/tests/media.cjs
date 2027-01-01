const {JSDOM}=require('jsdom')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const path=require('node:path')
const js=fs.readFileSync(path.resolve(__dirname,'../app/assets/media.js'),'utf8')
const body='<main class="workbench"><aside class="sidebar"><button data-device="d1" aria-pressed="true">D1</button></aside><article class="tile"><div class="screen"><video aria-hidden="false" tabindex="0"></video></div></article></main>'
async function run() {
  const w=new JSDOM(body,{url:'https://gate.test/mirror',runScripts:'outside-only'}).window
  const q=s=>w.document.querySelector(s)
  const check = w.eval(js)
  assert.equal(check(false).media,'')
  assert.equal(check(false).admin,false)
  w.RedawnClient={admin:true}
  assert.equal(check(false).admin,true)
  delete w.RedawnClient
  q('.tile').classList.add('playing')
  assert.equal(check(false).media,'ws')
  assert.equal(check(false).device,'d1')
  q('.tile').classList.add('compact')
  assert.equal(check(false).device,'')
  q('.tile').classList.remove('compact')
  q('video').srcObject={getVideoTracks:()=>[{}]}
  assert.equal(check(false).media,'rtc')
  q('video').srcObject=null
  q('main').insertAdjacentHTML('beforeend','<section class="edit-area"><iframe></iframe></section>')
  assert.equal(check(false).busy,true)
  q('.edit-area').remove()
  q('main').insertAdjacentHTML('beforeend','<dialog open></dialog>')
  assert.equal(check(false).busy,true)
  q('dialog').remove()
  assert.equal(check(false).busy,false)
  q('main').insertAdjacentHTML('beforeend','<button data-action="diagnostics" class="inspect">raw-v2 · WebRTC → WS</button>')
  assert.equal(check(false).media,'ws')
  q('.inspect').textContent='FrameBus · webrtc · webcodecs'
  assert.equal(check(false).media,'rtc')
  w.close()
  console.log('media state passed')
}
run().catch(e=>{console.error(e);process.exitCode=1})
