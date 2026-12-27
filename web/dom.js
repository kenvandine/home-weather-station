// Small element builders. Text always goes in as text, never as markup:
// sensor names come from the gateway and are not ours to trust.

function fill(el, attrs, kids) {
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'style' && typeof v === 'object') for (const [p, x] of Object.entries(v)) el.style.setProperty(p, x);
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const c of kids.flat(Infinity)) if (c !== null && c !== undefined && c !== false) el.append(c);
  return el;
}

export const h = (tag, attrs, ...kids) => fill(document.createElement(tag), attrs, kids);
export const s = (tag, attrs, ...kids) => fill(document.createElementNS('http://www.w3.org/2000/svg', tag), attrs, kids);

const tip = document.getElementById('tip');

// showTip places the shared tooltip near a point on the page. rows are
// {color, value, name}.
export function showTip(x, y, when, rows) {
  tip.replaceChildren(h('div', { class: 'when' }, when),
    ...rows.map((r) => h('div', {}, r.color && h('i', { style: { '--c': r.color } }), h('b', {}, r.value), r.name && h('span', { class: 'name' }, r.name))));
  tip.hidden = false;
  const b = tip.getBoundingClientRect();
  const left = x + 16 + b.width > innerWidth - 8 ? x - 16 - b.width : x + 16;
  tip.style.left = `${Math.max(8, left)}px`;
  tip.style.top = `${Math.min(Math.max(8, y - b.height / 2), innerHeight - b.height - 8)}px`;
}
export const hideTip = () => { tip.hidden = true; };

// sized redraws el whenever its size changes, until it leaves the page.
export function sized(el, draw) {
  let w = 0; let hgt = 0;
  const ro = new ResizeObserver(() => {
    if (!el.isConnected) { ro.disconnect(); return; }
    const b = el.getBoundingClientRect();
    if (!b.width || (Math.abs(b.width - w) < 1 && Math.abs(b.height - hgt) < 1)) return;
    w = b.width; hgt = b.height;
    draw(w, hgt);
  });
  ro.observe(el);
}
