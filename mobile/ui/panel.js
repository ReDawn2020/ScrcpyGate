// Do not construct an ALAS client or open a socket until Gate authorizes this specific instance.
(async () => {
  const root=document.querySelector('#root')
  const controller=new AbortController()
  const timer=setTimeout(()=>controller.abort(),15000)
  try {
    const r=await fetch('/alas/embed/proxy/'+location.search,{
      headers:{Accept:'application/json'},credentials:'same-origin',redirect:'error',
      signal:controller.signal,cache:'no-store'
    })
    if(!r.ok || !r.headers.get('content-type')?.includes('application/json')) throw new Error('denied')
    const grant=await r.json()
    if(typeof grant.admin!=='boolean' || typeof grant.config!=='string' || typeof grant.device_id!=='string' ||
       typeof grant.edit!=='boolean' || typeof grant.run!=='boolean' || grant.sg_ctx!=='' ||
       (!grant.admin && (!grant.config || !grant.device_id || !Array.isArray(grant.visible_tasks)))) throw new Error('scope')
    window.__REDawnGate=grant
    await import('/__rd/bridge.js')
    root.replaceChildren()
    await import('__ALAS_ENTRY__')
  } catch {
    delete window.__REDawnGate
    root.textContent='ALAS 暂时不可用，请检查实例权限或刷新。'
    const retry=document.createElement('button')
    retry.textContent='重新加载'
    retry.onclick=()=>location.reload()
    root.append(retry)
  } finally {clearTimeout(timer)}
})()
