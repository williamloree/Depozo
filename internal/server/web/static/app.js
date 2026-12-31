const all = (q, f) => document.querySelectorAll(q).forEach(f)
const lang = document.documentElement.lang

const longSpan = new URLSearchParams(location.search).get('h') === '168'

// "3 hours ago", with the full date in the reader's own time zone on hover.
const ago = new Intl.RelativeTimeFormat(lang, { numeric: 'auto' })
const units = [['minute', 60], ['hour', 3600], ['day', 86400], ['month', 2629800], ['year', 31557600]]
all('time', t => {
  const d = new Date(t.dateTime), s = (d - Date.now()) / 1000
  t.title = d.toLocaleString(lang, { dateStyle: 'full', timeStyle: 'short' })
  if (t.closest('.clock')) return t.textContent = d.toLocaleString(lang, { dateStyle: 'medium', timeStyle: 'short' })
  if (t.closest('.ticks')) return t.textContent = d.toLocaleString(lang, longSpan ? { day: 'numeric', month: 'short' } : { hour: '2-digit', minute: '2-digit' })
  if (t.closest('.day')) return t.textContent = d.toLocaleDateString(lang, { dateStyle: 'long' })
  const [unit, n] = units.findLast(([, n]) => Math.abs(s) >= n) ?? ['second', 1]
  t.textContent = unit === 'second' ? ago.format(0, 'second') : ago.format(Math.trunc(s / n), unit)
})

all('[data-copy]', b => {
  b.hidden = false
  b.addEventListener('click', async () => {
    const from = b.dataset.copy ? document.querySelector(b.dataset.copy) : b.previousElementSibling
    await navigator.clipboard.writeText(from.value)
    const use = b.querySelector('use'), icon = use.getAttribute('href')
    use.setAttribute('href', icon.replace('#copy', '#check'))
    setTimeout(() => use.setAttribute('href', icon), 1500)
  })
})

// Filters what the page already holds: no request.
all('[data-filter]', input => {
  input.closest('label').hidden = false
  const rows = document.querySelectorAll(`${input.dataset.filter} > li`)
  input.addEventListener('input', () => {
    const q = input.value.trim().toLowerCase()
    rows.forEach(r => r.hidden = !r.textContent.toLowerCase().includes(q))
  })
})

// Menus close on Escape, on a click elsewhere, or when another one opens.
const menus = [...document.querySelectorAll('details.menu')]
const close = but => menus.forEach(m => m !== but && (m.open = false))
addEventListener('click', e => close(e.target.closest('details.menu')))
menus.forEach(m => m.addEventListener('toggle', () => m.open && m.querySelector('[type=search]')?.focus()))
// A right click opens the menu of the thing under the pointer. Shift keeps the browser's own.
addEventListener('contextmenu', e => {
  const box = e.target.closest('[data-menu]'), menu = box?.querySelector('.dots')
  if (!menu || e.shiftKey || e.target.closest('input, textarea, .drop') || String(getSelection())) return
  e.preventDefault()
  close(menu)
  menu.open = true
  menu.classList.add('at')
  const drop = menu.querySelector('.drop'), fit = (at, size, all) => `${Math.max(8, Math.min(at, all - size - 8))}px`
  drop.style.right = 'auto'
  drop.style.left = fit(e.clientX, drop.offsetWidth, innerWidth)
  drop.style.top = fit(e.clientY, drop.offsetHeight, innerHeight)
})
menus.forEach(m => m.addEventListener('toggle', () => {
  if (m.open) return
  m.classList.remove('at')
  m.querySelector('.drop').removeAttribute('style')
}))
addEventListener('scroll', () => close(menus.find(m => !m.classList.contains('at'))), { passive: true })

// Small windows: the link or button says what to send where, and what to show already.
all('[data-open]', b => b.addEventListener('click', e => {
  e.preventDefault()
  const box = document.querySelector(b.dataset.open), form = box.querySelector('form')
  form.reset()
  if (b.dataset.action) form.setAttribute('action', b.dataset.action)
  for (const f of form.elements) if (f.type !== 'hidden' && f.name in b.dataset) f.value = b.dataset[f.name]
  box.querySelectorAll('[data-show]').forEach(x => x.textContent = b.dataset[x.dataset.show])
  close()
  box.showModal()
  form.querySelector('input:not([type=hidden]), select, textarea').focus()
}))
all('dialog', d => d.addEventListener('click', e => (e.target === d || e.target.closest('[data-close]')) && d.close()))
all('[data-preset]', box => {
  box.hidden = false
  box.addEventListener('click', e => e.target.value && (document.querySelector(box.dataset.preset).value = e.target.value))
})

addEventListener('keydown', e => {
  if (e.key === 'Escape') {
    const open = menus.find(m => m.open)
    close()
    if (open?.contains(document.activeElement)) open.querySelector('summary').focus()
  } else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && e.target.matches('textarea')) {
    e.target.form?.requestSubmit()
  } else if (e.key === '/' && !e.target.matches('input, textarea, select')) {
    const find = document.querySelector('main [data-filter]')
    if (find?.offsetParent) { e.preventDefault(); find.focus() }
  }
})

all('[data-preview]', box => {
  const [bar, text, view] = [box.querySelector('.switch'), box.querySelector('textarea'), box.querySelector('.md')]
  const [write, look] = bar.children
  const show = on => {
    text.hidden = on
    view.hidden = !on
    look.setAttribute('aria-pressed', on)
    write.setAttribute('aria-pressed', !on)
  }
  bar.hidden = false
  write.addEventListener('click', () => { show(false); text.focus() })
  look.addEventListener('click', async () => {
    const res = await fetch('/account/preview', { method: 'POST', body: new URLSearchParams({ body: text.value }) })
    if (!res.ok || res.redirected) return
    view.innerHTML = await res.text() // our own server's Markdown, with HTML escaped
    show(true)
  })
})

// A running log grows by polling; the page reloads once to show the final state.
const log = document.querySelector('[data-log]')
if (log) {
  let from = Number(log.dataset.from)
  const next = async () => {
    try {
      const res = await fetch(`${log.dataset.log}?from=${from}`)
      if (!res.ok) return
      const bytes = await res.arrayBuffer()
      from += bytes.byteLength
      const low = innerHeight + scrollY > document.body.scrollHeight - 80
      log.append(new TextDecoder().decode(bytes))
      if (low) scrollTo(0, document.body.scrollHeight)
      if (!['queued', 'running'].includes(res.headers.get('X-Run-State'))) return location.reload()
    } catch { /* network cut: try again */ }
    setTimeout(next, 1000)
  }
  next()
}

const count = (v, unit) => v.toLocaleString(lang, { style: 'unit', unit, maximumFractionDigits: 1 })

// What an environment uses, and its newest log lines. Nothing is asked while the tab is hidden.
const every = (sec, f) => { f(); setInterval(() => document.hidden || f(), sec * 1000) }
const load = document.querySelector('[data-load]')
if (load) every(5, async () => {
  const res = await fetch(load.dataset.load).catch(() => {})
  if (!res?.ok) return
  const now = await res.json()
  const text = { memory: v => count(v / 2 ** 20, 'megabyte'), cpu: v => count(v, 'percent') }
  for (const k in text) load.querySelector(`[data-${k}]`)?.replaceChildren(text[k](now[k]))
  for (const p of now.parts ?? []) load.querySelector(`[data-part="${p.id}"]`)?.replaceChildren(`${text.memory(p.memory)} · ${text.cpu(p.cpu)}`)
})
const tail = document.querySelector('[data-tail]')
if (tail) {
  tail.scrollTop = tail.scrollHeight
  every(3, async () => {
    const res = await fetch(tail.dataset.tail).catch(() => {})
    if (!res?.ok || res.redirected) return
    const text = await res.text()
    if (text === tail.textContent || String(getSelection())) return // keep what is being copied
    const low = tail.scrollTop + tail.clientHeight > tail.scrollHeight - 40
    tail.textContent = text
    if (low) tail.scrollTop = tail.scrollHeight
  })
}

// The page of an environment refreshes itself while something is being deployed.
if (document.querySelector('main .state.deploying')) setTimeout(() => location.reload(), 4000)

// The usual file name follows the choice, unless someone wrote another one.
const usual = { build: 'Dockerfile', compose: 'compose.yml', image: '', stack: '' }
all('.choice input', i => i.addEventListener('change', () => {
  const src = i.form.elements.source
  if (Object.values(usual).includes(src.value)) src.value = usual[i.value]
}))

// Parts of a page that take long to know arrive after it.
all('[data-fill]', async box => {
  const res = await fetch(box.dataset.fill).catch(() => {})
  if (res?.ok && !res.redirected) box.innerHTML = await res.text() // made by our own templates
})

// The clock of the server goes on from the time it gave.
all('[data-clock] b', b => {
  const [h, m, s] = b.textContent.split(':').map(Number), from = h * 3600 + m * 60 + s - performance.now() / 1000
  setInterval(() => {
    const now = Math.floor(from + performance.now() / 1000) % 86400
    b.textContent = [now / 3600, now / 60 % 60, now % 60].map(n => String(Math.floor(n)).padStart(2, '0')).join(':')
  }, 1000)
})

// Monitoring follows the machine, unless someone is reading a value.
if (document.querySelector('[data-refresh]')) setInterval(() => {
  if (!document.hidden && !document.querySelector('.tip, details[open], dialog[open]')) location.reload()
}, 60000)

const bytes = v => {
  const i = v >= 2 ** 30 ? 3 : v >= 2 ** 20 ? 2 : v >= 1024 ? 1 : 0
  return count(v / 1024 ** i, ['byte', 'kilobyte', 'megabyte', 'gigabyte'][i])
}
const say = { byte: bytes, rate: v => `${bytes(v)}/s`, percent: v => count(v, 'percent') }

// The values under the pointer, or under the arrow keys.
all('[data-points]', chart => {
  const { from, to, unit } = chart.dataset, points = JSON.parse(chart.dataset.points), names = JSON.parse(chart.dataset.names), plot = chart.querySelector('.plot')
  const colours = [...chart.querySelectorAll('svg g')].map(g => g.getAttribute('class'))
  const line = document.createElement('i'), tip = document.createElement('div')
  line.className = 'at'
  tip.className = 'tip'
  let i = points.length - 1
  const row = (name, value, colour) => {
    const p = document.createElement('span'), b = document.createElement('b')
    if (colour) p.append(Object.assign(document.createElement('i'), { className: colour }))
    b.textContent = value
    p.append(name, b)
    return p
  }
  const show = () => {
    const [at, ...v] = points[i], x = Math.max(0, (at - from) / (to - from))
    tip.replaceChildren(row(new Date(at * 1000).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' }), ''), ...v.map((n, k) => row(names[k], say[unit](n), colours[k])))
    line.style.left = `${x * 100}%`
    tip.style[x > .5 ? 'right' : 'left'] = `calc(${(x > .5 ? 1 - x : x) * 100}% + .5rem)`
    tip.style[x > .5 ? 'left' : 'right'] = 'auto'
    plot.append(line, tip)
  }
  const hide = () => { line.remove(); tip.remove() }
  plot.tabIndex = 0
  plot.addEventListener('pointermove', e => {
    const box = plot.getBoundingClientRect(), at = +from + (e.clientX - box.left) / box.width * (to - from)
    i = points.reduce((best, p, n) => Math.abs(p[0] - at) < Math.abs(points[best][0] - at) ? n : best, 0)
    show()
  })
  plot.addEventListener('pointerleave', hide)
  plot.addEventListener('blur', hide)
  plot.addEventListener('focus', show)
  plot.addEventListener('keydown', e => {
    const by = { ArrowLeft: -1, ArrowRight: 1 }[e.key]
    if (!by) return
    e.preventDefault()
    i = Math.min(points.length - 1, Math.max(0, i + by))
    show()
  })
})

// While Depozo replaces itself nothing answers; the new one sends this page on.
if (document.querySelector('[data-update]')) setInterval(async () => {
  const res = await fetch('/-/server/update').catch(() => {})
  if (res?.ok && res.redirected) location.assign('/-/server#version')
}, 2000)
