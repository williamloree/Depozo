// Dates in the reader's own time zone.
for (const t of document.querySelectorAll('time')) {
  t.textContent = new Date(t.dateTime).toLocaleString(document.documentElement.lang, { dateStyle: 'medium', timeStyle: 'short' })
}

for (const b of document.querySelectorAll('[data-copy]')) {
  b.hidden = false
  b.addEventListener('click', async () => {
    await navigator.clipboard.writeText(b.previousElementSibling.value)
    b.textContent = b.dataset.copy
  })
}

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
