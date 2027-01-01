const {JSDOM}=require('jsdom')
const assert=require('node:assert/strict')
const fs=require('node:fs')
const path=require('node:path')
const js=fs.readFileSync(path.resolve(__dirname,'../app/assets/shortcuts.js'),'utf8')
const documentBody='<main class="workbench"><button class="open-side">Devices</button><aside class="sidebar"><div class="lists"><button data-device="x">Phone</button><h2>ALAS<button data-layout="split">Mode</button></h2><button data-config="a">A</button></div></aside><button class="shade">Close</button></main>'
async function run() {
  const w=new JSDOM(documentBody,{url:'https://gate.test/mirror',runScripts:'outside-only'}).window
  const q=s=>w.document.querySelector(s)
  let clicks=[], focus
  w.document.addEventListener('click',e=>clicks.push(e.target.textContent))
  w.HTMLElement.prototype.scrollIntoView=function(){focus=this}
  q('.open-side').addEventListener('click',()=>q('aside').classList.add('opened'))
  q('.lists').scrollTop=80
  const act=w.eval(js)
  assert.equal(act('alas'),'ok')
  await new Promise(r=>setTimeout(r,100))
  assert.equal(focus,q('h2'))
  assert.deepEqual(clicks,['Devices'])
  assert.equal(act('devices'),'ok')
  await new Promise(r=>setTimeout(r,100))
  assert.equal(q('.lists').scrollTop,0)
  assert.deepEqual(clicks,['Devices'])
  assert.equal(act('back'),'closed')
  assert.deepEqual(clicks,['Devices','Close'])
  q('h2').remove()
  assert.equal(act('alas'),'hidden')
  q('main').remove()
  assert.equal(act('devices'),'wait')
  w.close()
  console.log('shortcuts passed')
}
run().catch(e=>{console.error(e);process.exitCode=1})
