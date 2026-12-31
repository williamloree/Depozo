// The colours first, before the page shows.
const theme = localStorage.theme || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')
document.documentElement.dataset.theme = theme

addEventListener('DOMContentLoaded', () => {
  const $ = s => document.querySelector(s)
  $('[data-theme-switch]').addEventListener('click', () => {
    const root = document.documentElement.dataset
    root.theme = localStorage.theme = root.theme === 'dark' ? 'light' : 'dark'
  })
  if (innerWidth < 960) $('.side').open = false

  // On this page
  const outline = $('.outline'), links = new Map()
  document.querySelectorAll('main h2[id], main h3[id]').forEach(h => {
    const a = Object.assign(document.createElement('a'), { href: '#' + h.id, textContent: h.textContent, className: h.localName })
    outline.append(a)
    links.set(h, a)
  })
  if (!links.size) outline.hidden = true
  const seen = new IntersectionObserver(list => list.forEach(e => {
    if (!e.isIntersecting) return
    links.forEach(a => a.removeAttribute('aria-current'))
    links.get(e.target).setAttribute('aria-current', 'true')
  }), { rootMargin: '-70px 0px -70% 0px' })
  links.forEach((_, h) => seen.observe(h))

  // Copy buttons
  document.querySelectorAll('main pre').forEach(pre => {
    const text = pre.textContent, b = Object.assign(document.createElement('button'), { type: 'button', className: 'copy', textContent: '⧉', ariaLabel: 'Copy' })
    b.addEventListener('click', () => navigator.clipboard.writeText(text.trim()).then(() => { b.textContent = '✓'; setTimeout(() => b.textContent = '⧉', 1500) }))
    pre.append(b)
  })

  // Search
  const box = $('.find'), input = box.querySelector('input'), list = box.querySelector('ul')
  const plain = s => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
  let pages
  input.addEventListener('input', async () => {
    pages ??= fetch(box.dataset.index).then(r => r.json()).then(all => all.filter(p => p.lang === document.documentElement.lang))
    const words = plain(input.value).split(/\s+/).filter(Boolean)
    const found = (await pages).filter(p => words.every(w => plain(p.title + ' ' + p.text).includes(w))).sort((a, b) => plain(b.title).includes(words[0]) - plain(a.title).includes(words[0]))
    list.hidden = !words.length
    list.replaceChildren(...(found.length ? found.slice(0, 8).map(p => {
      const li = document.createElement('li'), a = Object.assign(document.createElement('a'), { href: p.url }), small = document.createElement('small')
      const at = Math.max(0, plain(p.text).indexOf(words[0]) - 30)
      small.textContent = (at ? '…' : '') + p.text.slice(at, at + 90) + '…'
      a.append(p.title, small)
      li.append(a)
      return li
    }) : [Object.assign(document.createElement('li'), { textContent: box.dataset.none })]))
  })
  addEventListener('keydown', e => {
    if (e.key === '/' && document.activeElement !== input) { e.preventDefault(); input.focus() }
    if (e.key === 'Escape') { list.hidden = true; input.blur() }
    if (e.key === 'Enter' && document.activeElement === input) list.querySelector('a')?.click()
  })
  addEventListener('click', e => box.contains(e.target) || (list.hidden = true))
})
