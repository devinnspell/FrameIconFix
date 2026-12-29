// Runs inside Steam's own UI windows on the headset. It swaps the address of a
// missing icon for a picture sent from the PC. Nothing here waits for the PC:
// if the connection is lost, icons that were already sent keep working.
(() => {
  const BASE = '@BASE@', PROBE = '@PROBE@', VERSION = '@VERSION@', MARK = '/overlays/thumbnail';
  const old = window.__frameIconFix;
  if (old) { if (old.version === VERSION) { old.hello(); return; } old.stop(); }

  const proto = HTMLImageElement.prototype;
  const srcProp = Object.getOwnPropertyDescriptor(proto, 'src');
  const setAttr = Element.prototype.setAttribute;
  const realFetch = window.fetch.bind(window);
  const icons = new Map(), since = new Map(), told = new Map();
  const wasSrc = new WeakMap(), wasStyle = new WeakMap();
  const STYLES = ['background-image', 'mask-image', '-webkit-mask-image'];

  const send = o => { try { window.frameIconFixSend(JSON.stringify(o)); } catch {} };
  const keyOf = url => {
    if (typeof url !== 'string' || !url.includes(MARK)) return null;
    try { const u = new URL(url, BASE); return u.pathname.endsWith(MARK) ? u.searchParams.get('key') : null; } catch { return null; }
  };
  const tell = (key, how) => {
    if (!key || key === PROBE) return;
    const now = Date.now();
    if (now - (told.get(key) || 0) > 15000) { told.set(key, now); send({key, how}); }
  };
  const swapSrc = (url, img) => {
    const key = keyOf(url);
    if (!key) { if (!url.startsWith('data:')) wasSrc.delete(img); return url; }
    wasSrc.set(img, url);
    tell(key, 'img');
    return icons.get(key) || url;
  };

  Object.defineProperty(proto, 'src', {...srcProp, set(v) { srcProp.set.call(this, swapSrc(String(v), this)); }});
  proto.setAttribute = function (name, value) {
    return setAttr.call(this, name, String(name).toLowerCase() === 'src' ? swapSrc(String(value), this) : value);
  };

  const cssUrl = v => { const m = /url\((["']?)(.*?)\1\)/.exec(v || ''); return m && m[2]; };
  // Applies the current picture (or the original address) to one element.
  const fix = (el, only) => {
    let n = 0;
    if (el.localName === 'img') {
      const now = el.getAttribute('src') || '', first = keyOf(now) ? now : now.startsWith('data:') ? wasSrc.get(el) : null, key = keyOf(first);
      if (key && (!only || only === key)) {
        const next = swapSrc(first, el);
        if (next !== now) setAttr.call(el, 'src', next);
        if (icons.has(key)) n++;
      }
    }
    if (el.style) for (const p of STYLES) {
      const now = el.style.getPropertyValue(p), saved = wasStyle.get(el);
      const first = now.includes(MARK) ? now : saved && saved.p === p && now.includes('data:') ? saved.v : null;
      const key = first && keyOf(cssUrl(first));
      if (!key || (only && only !== key)) continue;
      wasStyle.set(el, {p, v: first});
      tell(key, 'css');
      const next = icons.has(key) ? `url("${icons.get(key)}")` : first;
      if (next !== now) el.style.setProperty(p, next);
      if (icons.has(key)) n++;
      break;
    }
    return n;
  };
  const visit = (root, only) => {
    let n = 0;
    for (const el of root.querySelectorAll('*')) {
      n += fix(el, only);
      if (el.shadowRoot) n += visit(el.shadowRoot, only);
      if (el.localName === 'iframe') { try { if (el.contentDocument) n += visit(el.contentDocument, only); } catch {} }
    }
    return n;
  };

  const watcher = new MutationObserver(list => {
    for (const m of list) {
      if (m.type === 'attributes') { fix(m.target); continue; }
      for (const node of m.addedNodes) if (node.nodeType === 1) { fix(node); visit(node); }
    }
  });
  watcher.observe(document, {subtree: true, childList: true, attributes: true, attributeFilter: ['src', 'style']});

  // Notices icons loaded in some way the code above doesn't cover.
  let loads = null;
  try {
    loads = new PerformanceObserver(list => {
      for (const e of list.getEntries()) {
        const key = keyOf(e.name);
        if (!key || key === PROBE || e.name.includes('iconfix=')) continue;
        tell(key, e.initiatorType);
        if (since.has(key) && e.startTime > since.get(key) + 50) send({key, how: e.initiatorType, late: true});
      }
    });
    loads.observe({type: 'resource', buffered: true});
  } catch {}

  const read = async key => {
    const stop = new AbortController(), timer = setTimeout(() => stop.abort(), 4000);
    try {
      const r = await realFetch(`${BASE}?key=${encodeURIComponent(key)}&iconfix=${Date.now()}`, {cache: 'no-store', signal: stop.signal});
      if (r.status >= 400) return '';
      return Array.from(new Uint8Array(await r.arrayBuffer())).join();
    } finally { clearTimeout(timer); }
  };

  window.__frameIconFix = {
    version: VERSION,
    hello() { told.clear(); send({hello: true}); visit(document); },
    // Does Steam itself have a picture for this overlay?
    async check(key) {
      try {
        const [mine, none] = await Promise.all([read(key), read(PROBE)]);
        return !mine || mine === none ? 'missing' : 'ok';
      } catch { return 'unknown'; }
    },
    async set(key, data) {
      if (data) { icons.set(key, data); since.set(key, performance.now()); } else { icons.delete(key); since.delete(key); }
      const placed = visit(document, key);
      if (!data) return {ok: true, placed};
      const test = new Image();
      const ok = await new Promise(done => { test.onload = () => done(true); test.onerror = () => done(false); srcProp.set.call(test, data); });
      return {ok, placed};
    },
    stop() {
      icons.clear();
      watcher.disconnect();
      if (loads) loads.disconnect();
      visit(document);
      Object.defineProperty(proto, 'src', srcProp);
      delete proto.setAttribute;
      delete window.__frameIconFix;
    },
  };
  window.__frameIconFix.hello();
})()
