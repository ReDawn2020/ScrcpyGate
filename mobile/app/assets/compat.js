(() => {
  if (!window.__rdReceiverReady) {
    window.__rdReceiverReady = true
    const proto = window.RTCRtpTransceiver?.prototype
    const original = proto?.setCodecPreferences
    if (original) {
      proto.setCodecPreferences = function(codecs) {
        try { return original.call(this, codecs) }
        catch (e) {
          // Some old WebViews reject a receive-only H.264 list if H.264 encoding is absent.
          // Empty preferences restore browser negotiation without changing the SDP.
          if (this.direction !== 'recvonly' || e.name !== 'InvalidModificationError' ||
              !/send codec capabilities/i.test(e.message) || !codecs.length) throw e
          return original.call(this, [])
        }
      }
    }
    const style=document.createElement('style')
    style.textContent='@media(orientation:landscape) and (min-width:480px) and (max-height:620px){'+
      'main.signin{display:grid!important;grid-template-columns:minmax(0,1fr) minmax(300px,56%)!important}'+
      'main.signin .art{display:grid!important;min-height:100dvh!important}'+
      'main.signin .entry{padding:12px 24px!important;gap:8px!important;justify-content:space-evenly!important}'+
      'main.signin #login-form{gap:9px!important}main.signin .brand{font-size:17px!important}'+
      'main.signin .entry .brand svg{width:29px;height:29px}'+
      'main.signin .entry .input,main.signin .entry .input input,main.signin .entry .input button{min-height:37px!important}'+
      'main.signin #login-submit{min-height:40px!important}main.signin #login-form .field{gap:4px!important}'+
      'main.signin .entry .intro{margin:0!important;font-size:12px!important}main.signin #login-form h1{font-size:22px!important}'+
      'main.signin .entry footer{font-size:10px!important}'+
      '}@media(orientation:landscape) and (max-height:405px){main.signin .entry .intro{display:none}'+
      'main.signin .entry{padding-block:7px!important;gap:5px!important}main.signin #login-form{gap:6px!important}}'
    document.head?.append(style)
  }
  // Older system WebViews may lack the cancellation combinator used by the Gate login form.
  if (window.AbortSignal && !AbortSignal.timeout) {
    AbortSignal.timeout = ms => {
      const c = new AbortController()
      setTimeout(()=>c.abort(new DOMException('Timeout','TimeoutError')),ms)
      return c.signal
    }
  }
  if (window.AbortSignal && !AbortSignal.any) {
    AbortSignal.any = signals => {
      const c = new AbortController()
      const stop = e => {
        for (const s of signals) s.removeEventListener('abort',stop)
        c.abort(e.target.reason)
      }
      for (const s of signals) {
        if (s.aborted) {stop({target:s});break}
        s.addEventListener('abort',stop,{once:true})
      }
      return c.signal
    }
  }
})()
