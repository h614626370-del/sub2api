import createDOMPurify from 'dompurify'

const SVG_NAMESPACE = 'http://www.w3.org/2000/svg'
const SIMPLE_SVG_ID = /^[A-Za-z0-9_.:-]+$/
const externalArtworkPurifier = createDOMPurify()
externalArtworkPurifier.addHook('uponSanitizeAttribute', (node, attr) => {
  if (node.namespaceURI !== SVG_NAMESPACE) return
  // The preview has its own opaque origin and DOM. Keep literal SVG IDs (e.g.
  // "head" or "title") that scripts and fragment references need to resolve.
  // HTML id/name attributes still go through DOMPurify's clobbering checks.
  if (attr.attrName === 'id' && SIMPLE_SVG_ID.test(attr.attrValue)) {
    attr.forceKeepAttr = true
  }
  // SVG <use> is supported solely for same-document references.
  if (node.localName === 'use' && (attr.attrName === 'href' || attr.attrName === 'xlink:href')) {
    attr.keepAttr = attr.attrValue.startsWith('#') && SIMPLE_SVG_ID.test(attr.attrValue.slice(1))
  }
})

// Scripts may animate inside the sandboxed iframe; the page cannot reach the network.
const PELICAN_CSP = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data: blob:; media-src data: blob:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; font-src data:; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'">`

export function readPelicanPreviewNonce(doc: Document = document): string {
  const nonce = doc.head.querySelector<HTMLScriptElement>('script[nonce]')?.nonce ?? ''
  return /^[A-Za-z0-9+/_=-]+$/.test(nonce) ? nonce : ''
}

export function authorizePelicanInlineScripts(html: string, nonce: string): string {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const validNonce = /^[A-Za-z0-9+/_=-]+$/.test(nonce)
  for (const script of doc.querySelectorAll('script')) {
    script.removeAttribute('nonce')
    // Both parent CSP and the iframe's inline-only CSP must permit execution.
    // Never grant a nonce to HTML or SVG external scripts.
    if (validNonce && !script.hasAttribute('src') && !script.hasAttribute('href') && !script.hasAttribute('xlink:href')) {
      script.setAttribute('nonce', nonce)
    }
  }
  return `<!doctype html>${doc.documentElement.outerHTML}`
}

export function extractPelicanHtml(raw: string): string {
  let html = raw.trim()
  // Already-decoded documents can contain backticks inside scripts. Only look
  // for Markdown wrapping when the response does not start with a document.
  const fenced = /^(?:<!doctype\s+html|<html|<svg)[\s>]/i.test(html) ? null : html.match(/```(?:html|xml)?\s*([\s\S]*?)```/i)
  if (fenced?.[1]) html = fenced[1].trim()
  const lower = html.toLowerCase()
  const start = Math.min(...['<!doctype html', '<html', '<svg'].map((marker) => {
    const index = lower.indexOf(marker)
    return index < 0 ? Number.MAX_SAFE_INTEGER : index
  }))
  if (start !== Number.MAX_SAFE_INTEGER) html = html.slice(start).trim()
  if (!/<(?:!doctype\s+html|html|svg)[\s>]/i.test(html)) return ''
  const end = html.toLowerCase().lastIndexOf('</html>')
  if (end >= 0) html = html.slice(0, end + '</html>'.length)
  if (!/<html[\s>]/i.test(html) && /<svg[\s>]/i.test(html)) {
    // Bare SVG: centre it and scale it down to the frame instead of the default 8px page margin.
    html = `<html><head><meta charset="utf-8"><title>Pelican test</title><style>html,body{margin:0;height:100%}body{display:flex;align-items:center;justify-content:center}svg{max-width:100%;max-height:100%}</style></head><body>${html}</body></html>`
  }
  // A CSP <meta> only covers markup parsed after it, so it leads the document rather than
  // following the model's <head>, which a comment or an earlier script could precede.
  // The parser moves it into an implicit <head>; the model's own <html>/<head> tags merge in.
  return `<!doctype html>${PELICAN_CSP}${html.replace(/^<!doctype[^>]*>/i, '')}`
}

/**
 * Imported artwork is rendered only inside PelicanArtworkPreview's opaque-origin
 * sandbox. Keep active HTML controls and external script loading out, but retain
 * self-contained animation (inline JS, CSS keyframes and SVG SMIL) so a copied
 * response_text behaves like the original local artwork. The document CSP still
 * blocks network connections, frames, objects, forms and non-data media.
 */
export function extractExternalPelicanHtml(raw: string): string {
  const html = extractPelicanHtml(raw)
  if (!html) return ''

  // DOMPurify correctly removes scripts by default. Save only classic inline
  // script bodies before sanitizing, then put them back as inertly parsed nodes;
  // they execute later only in the preview iframe (sandbox="allow-scripts").
  // External scripts/modules are not restored, and script text that could close
  // its HTML element is escaped before serialization.
  const source = new DOMParser().parseFromString(html, 'text/html')
  const inlineScripts = Array.from(source.querySelectorAll('script'))
    .filter((script) => {
      if (script.hasAttribute('src') || script.hasAttribute('href') || script.hasAttribute('xlink:href')) return false
      const type = (script.getAttribute('type') || '').trim().toLowerCase()
      return !type || ['text/javascript', 'application/javascript', 'text/ecmascript', 'application/ecmascript'].includes(type)
    })
    .map((script) => (script.textContent || '').replace(/<\/script/gi, '<\\/script'))

  const clean = externalArtworkPurifier.sanitize(html, {
    WHOLE_DOCUMENT: true,
    USE_PROFILES: { html: true, svg: true, svgFilters: true },
    ADD_TAGS: ['animate', 'set', 'animateMotion', 'animateTransform', 'use'],
    FORBID_TAGS: ['script', 'meta', 'base', 'link', 'form', 'a', 'area', 'iframe', 'object', 'embed', 'foreignobject'],
    FORBID_ATTR: ['srcset', 'action', 'formaction', 'target', 'ping'],
  })
  const safeDoc = new DOMParser().parseFromString(clean, 'text/html')
  for (const scriptText of inlineScripts) {
    if (!scriptText.trim()) continue
    const script = safeDoc.createElement('script')
    script.textContent = scriptText
    safeDoc.body.append(script)
  }
  return extractPelicanHtml(safeDoc.documentElement.outerHTML)
}
