((forceRelay, readAddress = false) => {
  function privateIP(s) {
    return typeof s === 'string' && /^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.)/.test(s) &&
      s.split('.').length === 4 && s.split('.').every(n => /^(0|[1-9][0-9]{0,2})$/.test(n) && +n < 256)
  }
  if (!window.__rdGateMedia) {
    const peers = new Set()
    const Native = window.RTCPeerConnection
    if (Native && forceRelay) {
      // This page only. The Gate player checks feature availability before making an offer.
      try { window.RTCPeerConnection = undefined } catch {}
    } else if (Native) {
      try {
        window.RTCPeerConnection = new Proxy(Native, {
          construct(target, args, derived) {
            const pc = Reflect.construct(target, args, derived)
            peers.add(pc)
            pc.addEventListener('signalingstatechange', () => {
              // ReDawnGate advertises its LAN mapping as srflx. Do not retain the SDP.
              const ips = []
              for (const line of (pc.remoteDescription?.sdp || '').split(/\r?\n/)) {
                if (!line.startsWith('a=candidate:')) continue
                const parts = line.split(/\s+/)
                if (parts[7] === 'srflx' && privateIP(parts[4])) ips.push(parts[4])
              }
              if (ips.length === 1) state.hint = ips[0]
            })
            pc.addEventListener('connectionstatechange', () => {
              if (['closed','failed'].includes(pc.connectionState)) peers.delete(pc)
            })
            return pc
          }
        })
      } catch {}
    }
    const state = window.__rdGateMedia = {kind:'rtc', collecting:false, hint:''}
    state.refresh = async () => {
      const client=window.RedawnClient
      if (state.reading || !document.querySelector('main.workbench a.admin-link[href="/admin"]')) return
      if (client?.api===1 && client.lan) {
        if(privateIP(client.lan)) state.hint=client.lan
        client.lan=''
        return
      }
      state.reading=true
      const abort = new AbortController()
      const timer = setTimeout(()=>abort.abort(),4500)
      try {
        const modern=client?.api===1
        const res=await fetch(modern?'/api/access-status?client=route':'/api/admin/video/runtime?area=quality',{
          credentials:'same-origin',cache:'no-store',redirect:'error',signal:abort.signal
        })
        if (!res.ok) return
        const data=await res.json()
        if (modern) {
          if (data.gate===1 && privateIP(data.lan_ip)) state.hint=data.lan_ip
          return
        }
        if (data.area !== 'quality') return
        const ip=data.values?.SG_RTC_LAN_IP ?? data.fields?.find(f=>f.name==='SG_RTC_LAN_IP')?.default
        if (privateIP(ip)) state.hint=ip
      } catch {} finally { clearTimeout(timer);state.reading=false }
    }
    state.collect = async () => {
      if (state.collecting) return
      state.collecting=true
      let kind='rtc'
      try {
        for (const pc of peers) {
          if (pc.connectionState === 'closed' || pc.connectionState === 'failed') { peers.delete(pc); continue }
          if (pc.connectionState !== 'connected') continue
          const report = await pc.getStats()
          let pair
          report.forEach(s => {
            if (s.type === 'transport' && s.selectedCandidatePairId) pair = report.get(s.selectedCandidatePairId)
          })
          if (!pair) continue
          const a=report.get(pair.localCandidateId)?.candidateType
          const b=report.get(pair.remoteCandidateId)?.candidateType
          if (a==='relay' || b==='relay') kind='turn'
          else if ([a,b].every(v=>['host','srflx','prflx'].includes(v))) kind='p2p'
        }
      } catch {} finally { state.kind=kind; state.collecting=false }
    }
  }
  const q = s => document.querySelector(s)
  const playing = document.querySelectorAll('main.workbench .tile.playing')
  const single = playing.length === 1 && !playing[0].classList.contains('compact')
  const device = single ? q('aside.sidebar [data-device][aria-pressed="true"]')?.dataset.device || '' : ''
  const focus = document.activeElement
  const busy = !!(q('dialog[open], .edit-area, .alas-card iframe') ||
    (focus && focus.matches('input, textarea, [contenteditable=true]')) ||
    q('#login-form input[placeholder]:not(:placeholder-shown)'))
  let media = ''
  if (playing.length) {
    const screen = playing[0].querySelector('.screen > [aria-hidden="false"]')
    const stats = q('main.workbench .inspect[data-action="diagnostics"]')?.textContent || ''
    const rtc = screen?.srcObject?.getVideoTracks?.().length ||
        /(^| · )webrtc( · |$)/.test(stats) ||
        (screen?.tagName === 'CANVAS' && playing[0].querySelectorAll('.screen > canvas').length === 2 &&
          screen === Array.from(playing[0].querySelectorAll('.screen > canvas')).pop())
    if (single && rtc) {
      window.__rdGateMedia.collect()
      media = window.__rdGateMedia.kind
    } else { media = 'ws'; window.__rdGateMedia.kind='rtc' }
  }
  if (readAddress && !forceRelay) window.__rdGateMedia.refresh()
  return {media, device, busy, admin:window.RedawnClient?.admin===true, hint:window.__rdGateMedia.hint}
})
