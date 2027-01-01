// The client supplies all executable code. Gate still verifies the session through /api/me.
(async () => {
  const root=document.getElementById('app')
  try {
    const r=await fetch('/api/access-status?client=1',{
      cache:'no-store',credentials:'same-origin',redirect:'error',
      headers:{Accept:'application/json'},signal:AbortSignal.timeout(12000)
    })
    if (!r.ok) throw new Error('HTTP '+r.status)
    const data=await r.json()
    if(data.ok!==true)throw new Error('gate')
    const site=data.gate===1?data.site:null
    window.ScrcpyGateConfig={
      title:typeof site?.title==='string'?site.title:'ReDawn Gate',
      locale:site?.locale==='en-US'?'en-US':'zh-CN',
      notice:typeof site?.notice==='string'?site.notice:'',
      remember:site?.remember!==false,
      version:typeof site?.version==='string'?site.version:''
    }
    window.RedawnClient={landscape:window.__rdOrientation===true,api:data.gate===1?1:0,panel:data.gate===1 && data.panel===true,admin:false,lan:data.lan_ip}
    await import('__GATE_ENTRY__')
  } catch (err) {
    root.textContent='无法载入工作台，请检查连接或访问权限。'
    const retry=document.createElement('button')
    retry.textContent='重试'
    retry.className='btn primary'
    retry.onclick=()=>location.reload()
    root.className='empty stack'
    root.append(retry)
  }
})()
