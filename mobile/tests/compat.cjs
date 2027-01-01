const fs=require('node:fs')
const {JSDOM}=require('jsdom')
const assert=require('node:assert/strict')
const script=fs.readFileSync(__dirname+'/../app/assets/compat.js','utf8')
const w=new JSDOM('<main class="workbench"><select class="direction"><option value="portrait">竖屏</option><option value="landscape">横屏</option></select></main>',{runScripts:'outside-only',url:'https://gate.example/mirror'}).window
let attempts=0
class Receiver{
  constructor(dir){this.direction=dir}
  setCodecPreferences(list){attempts++;if (list.length)throw new w.DOMException('Missing codec from send codec capabilities','InvalidModificationError')}
}
w.RTCRtpTransceiver=Receiver
w.eval(script)
const prefs=[{mimeType:'video/H264'}]
new Receiver('recvonly').setCodecPreferences(prefs)
assert.equal(attempts,2)
assert.throws(()=>new Receiver('sendonly').setCodecPreferences(prefs))
assert.equal(w.document.querySelector('.direction').value,'portrait')
w.close()
console.log('compatibility passed')
