(() => {
  // Page-side half of tokk, installed once per document in a CDP isolated world.
  // Everything it returns (names, states) is untrusted page data.
  if (globalThis.__tokk) return globalThis.__tokk;

  const MAX_NAME = 80;
  const MAX_VALUE = 60;
  const MAX_CLOSEST = 5;
  const MIN_TEXT = 50;
  const MAX_REWRITES = 3;

  const LANDMARKS = {
    nav: 'navigation', main: 'main', aside: 'complementary', footer: 'contentinfo',
    header: 'banner', form: 'form', section: 'region', dialog: 'dialog', output: 'status',
  };
  const NAMED_ONLY = new Set(['form', 'section']);
  const INTERACTIVE_ROLES = new Set([
    'button', 'link', 'textbox', 'searchbox', 'checkbox', 'radio', 'combobox',
    'listbox', 'slider', 'spinbutton', 'switch', 'tab', 'menuitem', 'option',
  ]);
  const LANDMARK_ROLES = new Set([
    'navigation', 'main', 'complementary', 'contentinfo', 'banner', 'form', 'region', 'search',
  ]);
  // Live regions and dialogs are named by their text, so a diff can say "Draft saved".
  const LIVE_ROLES = new Set(['dialog', 'alertdialog', 'alert', 'status']);
  const INPUT_ROLES = {
    search: 'searchbox', checkbox: 'checkbox', radio: 'radio', number: 'spinbutton',
    range: 'slider', submit: 'button', button: 'button', reset: 'button', image: 'button',
    file: 'button', color: 'button',
  };
  const EDITABLE_INPUTS = new Set(['text', 'search', 'email', 'url', 'tel', 'password', 'number', '']);
  // Payment names of docs/page-model.md section 7, matched without accents.
  // Reservations (checkout, book now, reservar, ordenar) are not payments.
  const IRREVERSIBLE_NAMES = [
    'pagar', 'pagar ahora', 'paga', 'comprar', 'comprar ahora', 'finalizar compra',
    'realizar pedido', 'hacer pedido', 'confirmar pedido', 'confirmar pago', 'confirmar compra',
    'suscribirse', 'donar', 'pay', 'pay now', 'buy', 'buy now', 'place order', 'complete order',
    'complete purchase', 'confirm order', 'confirm payment', 'confirm purchase', 'subscribe', 'donate',
  ];
  const IRREVERSIBLE_RE = new RegExp(
    '(^|[^\\p{L}\\p{N}])(' + IRREVERSIBLE_NAMES.join('|') + ')($|[^\\p{L}\\p{N}])', 'u');

  // clean keeps the full name, the index key; shown is for display only.
  const clean = (s) => (s || '').replace(/\s+/g, ' ').trim();
  const shown = (s) => (s.length > MAX_NAME ? s.slice(0, MAX_NAME - 1) + '…' : s);
  const norm = (s) => clean(s).toLowerCase();

  // Hidden subtree: display:none, visibility:hidden (unless a child re-shows
  // itself, which we do not descend through), aria-hidden, hidden attribute.
  const subtreeHidden = (el) => {
    if (el.hasAttribute('hidden') || el.getAttribute('aria-hidden') === 'true') return true;
    return getComputedStyle(el).display === 'none';
  };
  const selfInvisible = (el) => {
    const v = getComputedStyle(el).visibility;
    return v === 'hidden' || v === 'collapse';
  };

  const textOf = (node) => {
    let s = '';
    const walk = (n) => {
      if (n.nodeType === 3) { s += n.nodeValue; return; }
      if (n.nodeType !== 1) return;
      if (subtreeHidden(n)) return;
      if (n.tagName === 'IMG') { s += ' ' + (n.getAttribute('alt') || '') + ' '; return; }
      if (n.shadowRoot) n.shadowRoot.childNodes.forEach(walk);
      n.childNodes.forEach(walk);
    };
    walk(node);
    return clean(s);
  };

  const labelledBy = (el) => {
    const ids = el.getAttribute('aria-labelledby');
    if (!ids) return '';
    const root = el.getRootNode();
    return clean(ids.split(/\s+/).map((id) => {
      const t = root.getElementById ? root.getElementById(id) : null;
      return t ? textOf(t) : '';
    }).join(' '));
  };

  const roleOf = (el) => {
    const tag = el.tagName.toLowerCase();
    const explicit = (el.getAttribute('role') || '').split(/\s+/)[0];
    if (explicit && (INTERACTIVE_ROLES.has(explicit) || LANDMARK_ROLES.has(explicit) || LIVE_ROLES.has(explicit) || explicit === 'heading' || explicit === 'img')) {
      return explicit;
    }
    if (/^h[1-6]$/.test(tag)) return 'heading';
    if (tag === 'a') return el.hasAttribute('href') ? 'link' : '';
    if (tag === 'button') return 'button';
    if (tag === 'select') return 'combobox';
    if (tag === 'textarea') return 'textbox';
    if (tag === 'img') return el.getAttribute('alt') ? 'img' : '';
    if (tag === 'input') {
      const t = (el.getAttribute('type') || 'text').toLowerCase();
      if (t === 'hidden') return '';
      return INPUT_ROLES[t] || 'textbox';
    }
    return LANDMARKS[tag] || '';
  };

  const nameOf = (el, role) => {
    const lb = labelledBy(el);
    if (lb) return lb;
    const al = clean(el.getAttribute('aria-label'));
    if (al) return al;
    const tag = el.tagName.toLowerCase();
    if (LANDMARK_ROLES.has(role)) return '';
    if (tag === 'img') return clean(el.getAttribute('alt'));
    if (tag === 'input' || tag === 'select' || tag === 'textarea') {
      const t = (el.getAttribute('type') || '').toLowerCase();
      if (['submit', 'button', 'reset'].includes(t) && el.value) return clean(el.value);
      if (t === 'image') return clean(el.getAttribute('alt'));
      if (el.labels && el.labels.length) {
        // <label for> wins over a wrapping <label>.
        const all = Array.from(el.labels);
        const explicit = all.filter((l) => l.htmlFor && l.htmlFor === el.id);
        const l = (explicit.length ? explicit : all).map(textOf).join(' ');
        if (clean(l)) return clean(l);
      }
      return clean(el.getAttribute('title') || el.getAttribute('placeholder'));
    }
    return textOf(el) || clean(el.getAttribute('title')) || (role === 'link' || role === 'button' ? iconName(el, role) : '');
  };

  // Names for icon-only links and buttons: a titled descendant, an svg
  // <title>, and for links the shortened host and path of the target.
  const iconName = (el, role) => {
    for (const d of el.querySelectorAll('[title]')) {
      const t = subtreeHidden(d) ? '' : clean(d.getAttribute('title'));
      if (t) return t;
    }
    for (const t of el.querySelectorAll('svg > title')) {
      const s = clean(t.textContent);
      if (s) return s;
    }
    if (role !== 'link') return '';
    const href = el.getAttribute('href') || '';
    if (!href || href[0] === '#') return '';
    let u;
    try { u = new URL(el.href); } catch (e) { return ''; }
    return u.protocol === 'http:' || u.protocol === 'https:' ? clean(u.host + u.pathname) : '';
  };

  // ---- the index --------------------------------------------------------
  // entries: every element the outline reports, in document order. The
  // hashmaps answer "which element is this name" in O(1).
  const doc = Math.random().toString(36).slice(2);
  const ids = new WeakMap();
  const entryOf = new WeakMap();
  const observedRoots = new WeakSet();
  let seq = 0;
  let entries = [];
  let byRoleName = new Map(); // interactive entries: role \0 name -> entries
  let byName = new Map(); // interactive entries: name -> entries
  let allRoleName = new Map(); // every entry: role \0 name -> entries
  let allName = new Map(); // every entry: name -> entries
  let unnamed = 0;
  let dirty = true;
  let base = new Map();

  const push = (map, key, e) => {
    const l = map.get(key);
    if (l) l.push(e); else map.set(key, [e]);
  };

  const mutationInit = { subtree: true, childList: true, attributes: true, characterData: true };
  const watcher = new MutationObserver(() => { dirty = true; });
  const observeRoot = (root) => {
    if (observedRoots.has(root)) return;
    observedRoots.add(root);
    watcher.observe(root, mutationInit);
  };
  observeRoot(document);

  const visit = (el) => {
    if (subtreeHidden(el)) return;
    const role = roleOf(el);
    if (role && !selfInvisible(el)) {
      const name = nameOf(el, role);
      const tag = el.tagName.toLowerCase();
      // Unnamed generic regions and forms are noise.
      if (!(NAMED_ONLY.has(tag) && !el.getAttribute('role') && !name)) {
        const interactive = INTERACTIVE_ROLES.has(role);
        if (interactive && !name) {
          unnamed++; // nothing an agent could target by name
        } else {
          let id = ids.get(el);
          if (!id) { id = ++seq; ids.set(el, id); }
          const e = { id, el, role, name, interactive, level: 0 };
          if (role === 'heading') {
            e.level = /^h[1-6]$/.test(tag) ? Number(tag[1]) : Number(el.getAttribute('aria-level')) || 2;
          }
          entries.push(e);
          entryOf.set(el, e);
          const key = norm(name);
          push(allRoleName, role + '\0' + key, e);
          push(allName, key, e);
          if (interactive) {
            push(byRoleName, role + '\0' + key, e);
            push(byName, key, e);
          }
        }
      }
    }
    if (el.tagName === 'SCRIPT' || el.tagName === 'STYLE') return;
    if (el.shadowRoot) {
      observeRoot(el.shadowRoot);
      for (const c of el.shadowRoot.children) visit(c);
    }
    for (const c of el.children) visit(c);
  };

  const build = () => {
    entries = [];
    byRoleName = new Map(); byName = new Map(); allRoleName = new Map(); allName = new Map();
    unnamed = 0;
    if (document.documentElement) visit(document.documentElement);
    dirty = false;
  };

  // refresh rebuilds only when the DOM mutated. Layout-only changes do not
  // mutate anything, so the interactive elements are rechecked for visibility.
  const refresh = () => {
    if (!dirty) {
      for (const e of entries) {
        if (e.interactive && (!e.el.isConnected || !e.el.checkVisibility({ visibilityProperty: true }))) { dirty = true; break; }
      }
    }
    if (dirty) build();
  };

  // emptiness says why the page has nothing usable to outline, '' when it has:
  // a named entry, or entries next to at least MIN_TEXT characters of text.
  const emptiness = () => {
    refresh();
    if (entries.some((e) => e.name)) return '';
    const body = document.body;
    const text = body ? clean(body.innerText) : '';
    if (text.length >= MIN_TEXT) return entries.length ? '' : 'no_outline';
    if (document.readyState === 'loading' || text) return 'not_rendered';
    return body && body.querySelector(':not(script,style,template,noscript,link,meta)') ? 'not_rendered' : 'empty_page';
  };

  const outline = () => {
    const empty = emptiness();
    const nodes = entries.map((e) => {
      const n = { role: e.role, name: shown(e.name) };
      if (e.level) n.level = e.level;
      return n;
    });
    return { nodes, unnamed, empty };
  };

  // ---- state and diff ---------------------------------------------------
  const secretField = (el) => el.type === 'password'
    || /(^|\s)(cc-[a-z-]+|one-time-code)(\s|$)/.test(el.getAttribute('autocomplete') || '');

  const flag = (el, attr, on, off) => {
    const v = el.getAttribute(attr);
    return v === 'true' ? on : v === 'false' ? off : '';
  };

  const stateOf = (e) => {
    const el = e.el;
    const t = [];
    if (el.matches(':disabled') || el.getAttribute('aria-disabled') === 'true') t.push('disabled');
    if (e.role === 'checkbox' || e.role === 'radio' || e.role === 'switch') {
      const on = el.tagName === 'INPUT' ? el.checked : el.getAttribute('aria-checked') === 'true';
      t.push(on ? 'checked' : 'unchecked');
    }
    t.push(flag(el, 'aria-expanded', 'expanded', 'collapsed'));
    t.push(el.tagName === 'OPTION' ? (el.selected ? 'selected' : 'unselected') : flag(el, 'aria-selected', 'selected', 'unselected'));
    t.push(flag(el, 'aria-pressed', 'pressed', 'unpressed'));
    const isSelect = el.tagName === 'SELECT';
    if (e.role === 'textbox' || e.role === 'searchbox' || e.role === 'spinbutton' || isSelect) {
      let v = '';
      if (isSelect) v = el.selectedOptions.length ? el.selectedOptions[0].text : '';
      else if ('value' in el) v = el.value;
      else if (el.isContentEditable) v = el.textContent;
      v = clean(v);
      if (v && secretField(el)) v = '••••';
      if (v.length > MAX_VALUE) v = v.slice(0, MAX_VALUE - 1) + '…';
      t.push('value=' + v);
    }
    return t.filter(Boolean).join(' ');
  };

  const snapshot = () => {
    refresh();
    const m = new Map();
    for (const e of entries) m.set(e.id, { role: e.role, name: shown(e.name), state: stateOf(e) });
    return m;
  };

  const mark = () => { base = snapshot(); return true; };

  const diff = () => {
    const cur = snapshot();
    const out = [];
    for (const [id, c] of cur) {
      const b = base.get(id);
      if (!b) {
        const d = { op: '+', role: c.role, name: c.name };
        if (c.state) d.state = c.state;
        out.push(d);
      } else if (b.name !== c.name || b.state !== c.state) {
        const d = { op: '~', role: c.role, name: c.name };
        const was = b.state.split(' ').includes('disabled') && !c.state.split(' ').includes('disabled');
        const state = (was ? 'enabled ' : '') + c.state;
        if (state.trim()) d.state = state.trim();
        if (b.name !== c.name) d.was = b.name;
        out.push(d);
      }
    }
    for (const [id, b] of base) {
      if (!cur.has(id)) out.push({ op: '-', role: b.role, name: b.name });
    }
    return out;
  };

  // ---- targets ----------------------------------------------------------
  const trigrams = (s) => {
    const p = '  ' + s + ' ';
    const set = new Set();
    for (let i = 0; i + 3 <= p.length; i++) set.add(p.slice(i, i + 3));
    return set;
  };
  const dice = (a, b) => {
    let n = 0;
    for (const g of a) if (b.has(g)) n++;
    return a.size + b.size ? (2 * n) / (a.size + b.size) : 0;
  };
  // Fuzzy names for a target that did not match. It never acts on them.
  const closest = (key) => {
    const q = trigrams(key);
    const seen = new Set();
    const scored = [];
    for (const e of entries) {
      if (!e.interactive) continue;
      const name = shown(e.name);
      if (seen.has(name)) continue;
      seen.add(name);
      scored.push([dice(q, trigrams(norm(e.name))), name]);
    }
    return scored.filter((s) => s[0] >= 0.3).sort((x, y) => y[0] - x[0]).slice(0, MAX_CLOSEST).map((s) => s[1]);
  };

  const candidates = (list) => {
    const counts = new Map();
    return list.map((e) => {
      const k = e.role + '\0' + norm(e.name);
      const nth = (counts.get(k) || 0) + 1;
      counts.set(k, nth);
      return { role: e.role, name: shown(e.name), nth };
    });
  };

  // resolve returns the element itself, or a plain object saying why not.
  const resolve = (spec) => {
    refresh();
    const key = norm(spec.name);
    const list = (spec.role ? byRoleName.get(spec.role + '\0' + key) : byName.get(key)) || [];
    if (spec.nth) {
      const e = list[spec.nth - 1];
      return e ? e.el : { status: 'not_found', closest: closest(key) };
    }
    if (list.length === 0) return { status: 'not_found', closest: closest(key) };
    if (list.length > 1) return { status: 'ambiguous', candidates: candidates(list) };
    return list[0].el;
  };

  // ---- irreversibility (design section 5) -------------------------------
  // The name half of the payment gate; card fields are probed over CDP.
  const payName = (s) => IRREVERSIBLE_RE.test(norm(s).normalize('NFD').replace(/\p{M}/gu, ''));

  const payNamed = (el) => {
    const e = entryOf.get(el);
    return payName(e ? e.name : el.textContent);
  };

  // A plain navigation link only loads another page, so its name does not gate it.
  const navigates = (el) => {
    const href = (el.getAttribute('href') || '').trim();
    return el.tagName === 'A' && href !== '' && !href.startsWith('#') && /^https?:$/.test(el.protocol)
      && !el.hasAttribute('onclick') && norm(el.getAttribute('role')) !== 'button';
  };

  // A checkbox, radio or switch only flips its own state and never submits, so
  // its name ("Subscribe" to a newsletter) does not gate it.
  const toggles = (el) => {
    const role = norm(el.getAttribute('role'));
    if (role) return ['checkbox', 'radio', 'switch'].includes(role);
    return el.tagName === 'INPUT' && ['checkbox', 'radio'].includes(el.type);
  };

  // The element Enter or Space would activate: for Enter in a form field, the
  // form's default submit button.
  const activated = (enter) => {
    let el = document.activeElement;
    while (el && el.shadowRoot && el.shadowRoot.activeElement) el = el.shadowRoot.activeElement;
    if (!el || el === document.body) return null;
    if (enter && el.tagName === 'INPUT' && el.form && !['submit', 'button', 'image', 'reset'].includes(el.type)) {
      const submit = [...el.form.elements].find((c) => c.type === 'submit' || c.type === 'image');
      return submit || el;
    }
    return el;
  };

  // ---- actionability ----------------------------------------------------
  const check = (el) => {
    if (!el.isConnected) return { connected: false };
    const r = el.getBoundingClientRect();
    return {
      connected: true,
      visible: el.checkVisibility({ visibilityProperty: true, opacityProperty: true }) && r.width > 0 && r.height > 0,
      disabled: el.matches(':disabled') || el.getAttribute('aria-disabled') === 'true',
      editable: el.tagName === 'TEXTAREA' ? !el.readOnly
        : el.tagName === 'INPUT' ? EDITABLE_INPUTS.has(el.type) && !el.readOnly
          : el.isContentEditable,
      select: el.tagName === 'SELECT',
      vw: innerWidth,
      vh: innerHeight,
    };
  };

  // frame waits for the next animation frame, or 50ms where frames are starved.
  const frame = () => new Promise((resolveFrame) => {
    let done = false;
    const f = () => { if (!done) { done = true; resolveFrame(); } };
    requestAnimationFrame(f);
    setTimeout(f, 50);
  });

  // stable resolves once the box has not moved for three frames.
  const stable = async (el) => {
    let prev = null;
    let same = 0;
    for (let i = 0; i < 30; i++) {
      if (!el.isConnected) return 'stale';
      const r = el.getBoundingClientRect();
      const k = [r.x, r.y, r.width, r.height].join(',');
      if (k === prev) { if (++same >= 2) return 'stable'; } else { same = 0; prev = k; }
      await frame();
    }
    return 'unstable';
  };

  // reaches: does a hit-test result belong to the target (or is its label)?
  const reaches = (el, hit) => {
    for (let n = hit; n; n = n.parentNode || n.host) {
      if (n === el) return true;
    }
    const label = hit.closest && hit.closest('label');
    return !!label && label.control === el;
  };

  const describe = (el) => el.tagName.toLowerCase() + (el.id ? '#' + el.id : '');

  // prepareText selects the field's content (replace) or moves to its end (append).
  const prepareText = (el, append) => {
    if (el.isContentEditable && !('value' in el)) {
      const sel = getSelection();
      sel.selectAllChildren(el);
      if (append) sel.collapseToEnd();
      return;
    }
    try {
      if (append) el.setSelectionRange(el.value.length, el.value.length);
      else el.select();
    } catch (err) { /* number and email fields have no selection API */ }
  };

  const chooseOption = (el, want) => {
    const w = norm(want);
    const opts = Array.from(el.options);
    const o = opts.find((x) => norm(x.text) === w) || opts.find((x) => x.value === want);
    if (!o) return { error: 'option_not_found' };
    if (o.disabled) return { error: 'option_disabled' };
    el.value = o.value;
    o.selected = true;
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    return { ok: true };
  };

  // ---- waiting without sleeping ----------------------------------------
  // quiet resolves after ms without mutations, or at the cap. A node rewritten
  // over MAX_REWRITES times (ticker, spinner) stops counting; new elements count.
  const quiet = (ms, cap) => new Promise((resolveQuiet) => {
    let t;
    const rewrites = new WeakMap();
    const counts = (r) => {
      if (Array.from(r.addedNodes).some((n) => n.nodeType === 1)) return true;
      const n = (rewrites.get(r.target) || 0) + 1;
      rewrites.set(r.target, n);
      return n <= MAX_REWRITES;
    };
    const obs = new MutationObserver((records) => {
      if (!records.filter(counts).length) return;
      clearTimeout(t);
      t = setTimeout(() => end('quiet'), ms);
    });
    const end = (v) => { clearTimeout(t); clearTimeout(c); obs.disconnect(); resolveQuiet(v); };
    obs.observe(document, mutationInit);
    t = setTimeout(() => end('quiet'), ms);
    const c = setTimeout(() => end('cap'), cap);
  });

  // content waits, for at most cap, until a blank page renders and settles.
  const content = (ms, cap) => {
    if (!emptiness()) return null;
    return new Promise((resolveContent) => {
      const end = () => { clearTimeout(t); obs.disconnect(); resolveContent(); };
      const obs = new MutationObserver(() => { if (!emptiness()) end(); });
      const t = setTimeout(end, cap);
      obs.observe(document, mutationInit);
    }).then(() => quiet(ms, cap));
  };

  const appeared = (spec) => {
    refresh();
    if (spec.role) return (allRoleName.get(spec.role + '\0' + norm(spec.name)) || []).length > 0;
    const key = norm(spec.text);
    return allName.has(key) || norm(document.body ? document.body.innerText : '').includes(key);
  };

  const waitFor = (spec, cap) => new Promise((resolveWait) => {
    if (appeared(spec)) { resolveWait(true); return; }
    const end = (v) => { clearTimeout(t); obs.disconnect(); resolveWait(v); };
    const obs = new MutationObserver(() => { if (appeared(spec)) end(true); });
    const t = setTimeout(() => end(false), cap);
    obs.observe(document, mutationInit);
  });

  // waitTarget resolves true once a target resolves (even ambiguously), false at the cap.
  const waitTarget = (spec, cap) => new Promise((resolveWait) => {
    const found = () => resolve(spec).status !== 'not_found';
    if (found()) { resolveWait(true); return; }
    const end = (v) => { clearTimeout(t); obs.disconnect(); resolveWait(v); };
    const obs = new MutationObserver(() => { if (found()) end(true); });
    const t = setTimeout(() => end(false), cap);
    obs.observe(document, mutationInit);
  });

  // wall reports the generic signals a verification, captcha or login page
  // shows: its title, how much text it has, a challenge widget, a password
  // field, a one-time-code field.
  const wall = () => ({
    title: clean(document.title).slice(0, 120),
    text: document.body ? clean(document.body.innerText).length : 0,
    widget: !!document.querySelector('.g-recaptcha,.h-captcha,.cf-turnstile,[data-sitekey],iframe[src*="recaptcha"],iframe[src*="hcaptcha"],iframe[src*="challenges.cloudflare.com"]'),
    password: !!document.querySelector('input[type=password]'),
    otp: !!document.querySelector('input[autocomplete~="one-time-code"]'),
  });

  return (globalThis.__tokk = {
    doc, outline, wall, resolve, payName, payNamed, navigates, toggles, activated, check, stable, reaches, describe,
    prepareText, chooseOption, quiet, content, waitFor, waitTarget, mark, diff,
  });
})()
