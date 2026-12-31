const all = (q, f) => document.querySelectorAll(q).forEach(f)
const lang = document.documentElement.lang

// "3 hours ago", with the full date in the reader's own time zone on hover.
const ago = new Intl.RelativeTimeFormat(lang, { numeric: 'auto' })
const units = [['minute', 60], ['hour', 3600], ['day', 86400], ['month', 2629800], ['year', 31557600]]
all('time', t => {
  const d = new Date(t.dateTime), s = (d - Date.now()) / 1000
  t.title = d.toLocaleString(lang, { dateStyle: 'full', timeStyle: 'short' })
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

// What an environment uses, and its newest log lines. Nothing is asked while the tab is hidden.
const every = (sec, f) => { f(); setInterval(() => document.hidden || f(), sec * 1000) }
const load = document.querySelector('[data-load]')
if (load) every(5, async () => {
  const res = await fetch(load.dataset.load).catch(() => {})
  if (!res?.ok) return
  const { memory, cpu } = await res.json()
  const n = (v, unit) => v.toLocaleString(lang, { style: 'unit', unit, maximumFractionDigits: 1 })
  load.querySelector('[data-memory]').textContent = n(memory / 2 ** 20, 'megabyte')
  load.querySelector('[data-cpu]').textContent = n(cpu, 'percent')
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
const usual = { build: 'Dockerfile', compose: 'compose.yml', image: '' }
all('.choice input', i => i.addEventListener('change', () => {
  const src = i.form.elements.source
  if (Object.values(usual).includes(src.value)) src.value = usual[i.value]
}))
