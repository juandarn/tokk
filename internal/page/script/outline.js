(() => {
  // Single DFS over the DOM (open shadow roots included). Emits landmarks,
  // headings, links, form controls and images, in document order.
  const MAX_NAME = 80;
  const out = [];
  let unnamed = 0;

  const LANDMARKS = {
    nav: 'navigation', main: 'main', aside: 'complementary', footer: 'contentinfo',
    header: 'banner', form: 'form', section: 'region',
  };
  const NAMED_ONLY = new Set(['form', 'section']);
  const INTERACTIVE_ROLES = new Set([
    'button', 'link', 'textbox', 'searchbox', 'checkbox', 'radio', 'combobox',
    'listbox', 'slider', 'spinbutton', 'switch', 'tab', 'menuitem', 'option',
  ]);
  const LANDMARK_ROLES = new Set([
    'navigation', 'main', 'complementary', 'contentinfo', 'banner', 'form', 'region', 'search',
  ]);
  const INPUT_ROLES = {
    search: 'searchbox', checkbox: 'checkbox', radio: 'radio', number: 'spinbutton',
    range: 'slider', submit: 'button', button: 'button', reset: 'button', image: 'button',
    file: 'button', color: 'button',
  };

  const clean = (s) => {
    s = (s || '').replace(/\s+/g, ' ').trim();
    return s.length > MAX_NAME ? s.slice(0, MAX_NAME - 1) + '…' : s;
  };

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
    if (explicit && (INTERACTIVE_ROLES.has(explicit) || LANDMARK_ROLES.has(explicit) || explicit === 'heading' || explicit === 'img')) {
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

  const visit = (el) => {
    if (subtreeHidden(el)) return;
    const role = roleOf(el);
    if (role && !selfInvisible(el)) {
      const name = nameOf(el, role);
      const tag = el.tagName.toLowerCase();
      // Unnamed generic regions and forms are noise.
      if (!(NAMED_ONLY.has(tag) && !el.getAttribute('role') && !name)) {
        if (INTERACTIVE_ROLES.has(role) && !name) {
          unnamed++; // nothing an agent could target by name
        } else {
          const node = { role, name };
          if (role === 'heading') {
            node.level = /^h[1-6]$/.test(tag) ? Number(tag[1]) : Number(el.getAttribute('aria-level')) || 2;
          }
          out.push(node);
        }
      }
    }
    if (el.tagName === 'SCRIPT' || el.tagName === 'STYLE') return;
    if (el.shadowRoot) for (const c of el.shadowRoot.children) visit(c);
    for (const c of el.children) visit(c);
  };

  visit(document.documentElement);
  return { nodes: out, unnamed };
})()
