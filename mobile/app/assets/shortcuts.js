(action => {
  const q = selector => document.querySelector(selector)
  if (action === 'back') {
    const dialog = Array.from(document.querySelectorAll('dialog[open]')).pop()
    if (dialog) {
      dialog.dispatchEvent(new Event('cancel', {cancelable:true}))
      return 'closed'
    }
    const shade = q('main.workbench .shade')
    if (shade) { shade.click(); return 'closed' }
    return 'history'
  }
  const side = q('main.workbench aside.sidebar')
  if (!side) return 'wait'
  const heading = side.querySelector('[data-layout="split"]')?.closest('h2')
  if (action === 'alas' && !heading) return 'hidden'
  if (!side.classList.contains('opened') && (side.classList.contains('collapsed') ||
      side.getBoundingClientRect().right <= 1 || getComputedStyle(side).visibility === 'hidden')) {
    q('main.workbench button.open-side')?.click()
  }
  setTimeout(() => {
    if (action === 'alas') heading?.scrollIntoView({block:'start'})
    else if (side.querySelector('.lists')) side.querySelector('.lists').scrollTop = 0
  }, 50)
  return 'ok'
})
