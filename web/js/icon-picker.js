// A [data-icon-picker] picks the icon of a category form, see categories.iconPicker: a
// built-in icon in a color, an emoji or an uploaded image, held in its hidden inputs
// icon_kind and icon_value, its icon_color radios and its file input. A
// preview shows the icon picked, its default one without.
// Each [data-box] lists all the icons or emojis by group, in the order of the
// [data-group] buttons above it that scroll it to their group, or those its search
// finds, in english or russian. They are fetched as their tab first shows, from
// web/static/dist/icons, which cmd/icons writes, at URLs with their version,
// which the browser then keeps: other pages never load them. The icons are drawn from
// its data-sprite, the URL of the sprite before an icon name.
(() => {
  // the parsed files by URL, fetched once a page
  const files = new Map();
  // the image picked to upload as a data: URL, which the CSP lets show, unlike blob:
  const previews = new WeakMap();

  const words = s => s.toLocaleLowerCase().replaceAll('ё', 'е').split(/\s+/).filter(Boolean);
  // stem cuts the ending of a russian word, so "подарки" finds "подарок".
  const stem = w => (/[а-я]/.test(w) && w.length > 4 ? w.slice(0, Math.max(4, w.length - 2)) : w);
  const field = (picker, name) => picker.querySelector(`input[name="${name}"]`);

  function load(url, parse) {
    if (!files.has(url)) {
      const p = fetch(url)
        .then(res => {
          if (!res.ok) throw new Error(`${url}: ${res.status}`);
          return res.json();
        })
        .then(parse);
      p.catch(() => files.delete(url));
      files.set(url, p);
    }
    return files.get(url);
  }

  // an icon's category is the names of its group in all languages, matched last
  const loadIcons = picker =>
    load(picker.dataset.icons, d => {
      const groups = new Map(d.groups.map(g => [g.key, words(Object.values(g.labels).join(' '))]));
      return d.icons.map(([name, group, keywords]) => ({
        name,
        group,
        parts: name.split('-'),
        category: groups.get(group),
        tags: keywords.split(' '),
      }));
    });

  const loadEmojis = picker =>
    load(picker.dataset.emojis, d =>
      d.emojis.map(([emoji, group, labels, keywords]) => ({ emoji, group, labels, tags: keywords.split(' ') })),
    );

  // iconScore rates how well icon ic matches word w, 0 when it does not: the same
  // ranking as icons.Search, keep the two in step.
  function iconScore(ic, w) {
    if (ic.name === w) return 100;
    if (ic.name.startsWith(w)) return 60;
    if (ic.parts.includes(w)) return 50;
    if (ic.tags.includes(w)) return 40;
    if (ic.name.includes(w)) return 30;
    if (ic.tags.some(t => t.startsWith(w))) return 20;
    if (ic.category.some(c => c.startsWith(w))) return 10;
    const st = stem(w);
    if (st !== w && ic.tags.some(t => t.startsWith(st))) return 5;
    return 0;
  }

  function emojiScore(e, w) {
    if (e.emoji.replaceAll('\uFE0F', '') === w.replaceAll('\uFE0F', '')) return 100;
    if (e.tags.includes(w)) return 30;
    if (e.tags.some(t => t.startsWith(w))) return 10;
    const st = stem(w);
    if (st !== w && e.tags.some(t => t.startsWith(st))) return 5;
    return 0;
  }

  // rank returns the items matching every word of ws by score, the best first, the
  // shorter key first among equal scores.
  function rank(items, ws, score, key) {
    const hits = [];
    for (const it of items) {
      let total = 0;
      for (const w of ws) {
        const s = score(it, w);
        if (s === 0) {
          total = 0;
          break;
        }
        total += s;
      }
      if (total > 0) hits.push([it, total]);
    }
    hits.sort((a, b) => b[1] - a[1] || key(a[0]).length - key(b[0]).length);
    return hits.map(([it]) => it);
  }

  const searchIcons = async (picker, query) => rank(await loadIcons(picker), words(query), iconScore, ic => ic.name);
  const searchEmojis = async (picker, query) =>
    rank(await loadEmojis(picker), words(query), emojiScore, e => e.emoji);

  function svgIcon(picker, name, size) {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    svg.setAttribute('width', size);
    svg.setAttribute('height', size);
    svg.setAttribute('aria-hidden', 'true');
    const use = document.createElementNS(ns, 'use');
    use.setAttribute('href', picker.dataset.sprite + name);
    svg.append(use);
    return svg;
  }

  function option(picker, icons, it, picked, lang) {
    const value = icons ? it.name : it.emoji;
    const label = icons ? it.name : (it.labels[lang] ?? it.labels.en);
    const b = document.createElement('button');
    b.type = 'button';
    b.setAttribute('role', 'radio');
    b.dataset.value = value;
    b.setAttribute('aria-checked', String(value === picked));
    b.setAttribute('aria-label', label);
    b.title = label;
    if (icons) {
      b.append(svgIcon(picker, value, 24));
    } else {
      b.textContent = value;
    }
    return b;
  }

  function grid(buttons, label) {
    const g = document.createElement('div');
    g.className = 'icon-picker-grid';
    g.setAttribute('role', 'radiogroup');
    g.setAttribute('aria-label', label);
    g.append(...buttons);
    return g;
  }

  // show lists in the box of panel the icons or emojis its search finds, all of them by
  // group without a query. It returns false when it did not: the fetch failed, or the
  // search changed meanwhile.
  async function show(panel, query) {
    const picker = panel.closest('[data-icon-picker]');
    const box = panel.querySelector('[data-box]');
    const icons = box.dataset.box === 'icons';
    const picked = field(picker, 'icon_kind').value === (icons ? 'builtin' : 'emoji')
      ? field(picker, 'icon_value').value
      : null;
    const lang = document.documentElement.lang.split('-')[0];
    let items;
    try {
      if (words(query).length === 0) {
        items = icons ? await loadIcons(picker) : await loadEmojis(picker);
      } else if (icons) {
        items = await searchIcons(picker, query);
      } else {
        items = await searchEmojis(picker, query);
      }
    } catch (err) {
      console.error('icon picker', err);
      return false;
    }
    if (panel.querySelector('[data-search]').value !== query) return false;
    if (words(query).length > 0) {
      box.replaceChildren(grid(items.map(it => option(picker, icons, it, picked, lang)), query));
    } else {
      const byGroup = Map.groupBy(items, it => it.group);
      box.replaceChildren(
        ...[...panel.querySelectorAll('.icon-picker-groups [data-group]')].map(chip => {
          const section = document.createElement('section');
          section.dataset.group = chip.dataset.group;
          const h = document.createElement('h4');
          h.textContent = chip.textContent;
          const its = byGroup.get(chip.dataset.group) ?? [];
          section.append(h, grid(its.map(it => option(picker, icons, it, picked, lang)), chip.textContent));
          return section;
        }),
      );
    }
    box.scrollTop = 0;
    panel.querySelector('[data-empty]').hidden = items.length > 0;
    return true;
  }

  // fill lists all the icons or emojis in the boxes of the tabs shown, once, scrolled to
  // the one picked.
  async function fill() {
    for (const panel of document.querySelectorAll('[data-icon-picker] [role="tabpanel"]:not([hidden])')) {
      const box = panel.querySelector('[data-box]');
      if (!box || box.childElementCount > 0 || box.dataset.filling) continue;
      box.dataset.filling = '1';
      const shown = await show(panel, panel.querySelector('[data-search]').value);
      delete box.dataset.filling;
      const b = shown && box.querySelector('[aria-checked="true"]');
      if (b) box.scrollTop = b.offsetTop - box.clientHeight / 3;
    }
  }

  document.addEventListener('DOMContentLoaded', fill);
  document.addEventListener('htmx:after:settle', fill);
  document.addEventListener('ot-tab-change', fill);

  function render(picker) {
    const kind = field(picker, 'icon_kind').value;
    let el;
    if (kind === 'builtin') {
      el = svgIcon(picker, field(picker, 'icon_value').value, 32);
    } else if (kind === 'emoji') {
      el = document.createElement('span');
      el.textContent = field(picker, 'icon_value').value;
    } else if (kind === 'custom') {
      el = document.createElement('img');
      el.src = previews.get(picker) ?? picker.dataset.image;
      el.alt = '';
    } else {
      el = document.createElement('span');
      el.className = 'text-light';
      el.append(svgIcon(picker, picker.dataset.default, 32));
    }
    picker.querySelector('[data-preview]').replaceChildren(el);
    picker.querySelector('[data-clear]').hidden = kind === '';
  }

  // dropImage forgets the image picked to upload, so the form does not send it.
  function dropImage(picker) {
    const file = field(picker, 'icon_image');
    if (file) file.value = '';
    previews.delete(picker);
  }

  function pick(picker, kind, value) {
    field(picker, 'icon_kind').value = kind;
    field(picker, 'icon_value').value = value;
    if (kind !== 'custom') dropImage(picker);
    for (const b of picker.querySelectorAll('[data-box] [role="radio"]')) {
      const box = b.closest('[data-box]').dataset.box;
      b.setAttribute('aria-checked', String(box === (kind === 'builtin' ? 'icons' : 'emojis') && b.dataset.value === value));
    }
    render(picker);
  }

  const pickerOf = el => el.closest?.('[data-icon-picker]');

  const timers = new WeakMap();
  document.addEventListener('input', e => {
    const picker = pickerOf(e.target);
    if (!picker) return;
    if (e.target.matches('[data-search]')) {
      clearTimeout(timers.get(e.target));
      timers.set(e.target, setTimeout(() => show(e.target.closest('[role="tabpanel"]'), e.target.value), 150));
      return;
    }
    // a custom color is the value of its radio, picked with it
    if (e.target.matches('[data-custom-color]')) {
      const radio = e.target.parentElement.querySelector('input[type="radio"]');
      radio.value = e.target.value;
      radio.checked = true;
      picker.querySelector('[data-preview]').style.setProperty('--icon-color', radio.value);
    }
  });

  document.addEventListener('change', e => {
    const picker = pickerOf(e.target);
    if (!picker) return;
    if (e.target.name === 'icon_color') {
      picker.querySelector('[data-preview]').style.setProperty('--icon-color', e.target.value || 'currentColor');
      return;
    }
    if (e.target.name === 'icon_image') {
      const f = e.target.files[0];
      if (f) shrink(picker, e.target, f);
    }
  });

  const dataURL = f =>
    new Promise((res, rej) => {
      const reader = new FileReader();
      reader.onload = () => res(reader.result);
      reader.onerror = () => rej(reader.error);
      reader.readAsDataURL(f);
    });

  // shrink puts in input, in place of the image f picked, the middle square of it
  // iconSize pixels wide, as WebP, or PNG where the browser does not write WebP: a
  // photo of any size fits domain.MaxIconImage, and an SVG, which the server does not
  // take, as it may hold scripts, becomes a picture. It keeps the file as picked when
  // the browser cannot draw it, for the server to judge.
  const iconSize = 128;
  async function shrink(picker, input, f) {
    let file = f;
    try {
      // an <img> of a data: URL, as the CSP allows, draws an SVG too, unlike createImageBitmap
      const img = new Image();
      img.src = await dataURL(f);
      await img.decode();
      // an SVG without its own size draws at the size asked for
      const w = img.naturalWidth || iconSize;
      const h = img.naturalHeight || iconSize;
      const side = Math.min(w, h);
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = Math.min(iconSize, side);
      canvas.getContext('2d').drawImage(img, (w - side) / 2, (h - side) / 2, side, side, 0, 0, canvas.width, canvas.height);
      const blob = await new Promise(res => canvas.toBlob(res, 'image/webp', 0.9));
      const ext = blob.type === 'image/webp' ? 'webp' : 'png';
      file = new File([blob], `icon.${ext}`, { type: blob.type });
      const dt = new DataTransfer();
      dt.items.add(file);
      input.files = dt.files;
    } catch (err) {
      console.error('icon picker: shrink image', err);
    }
    previews.set(picker, await dataURL(file));
    pick(picker, 'custom', '');
  }

  // Enter in a search would send the form.
  document.addEventListener('keydown', e => {
    if (e.key === 'Enter' && pickerOf(e.target) && e.target.matches('[data-search]')) e.preventDefault();
  });

  document.addEventListener('click', e => {
    const picker = pickerOf(e.target);
    if (!picker) return;
    if (e.target.closest('[data-clear]')) {
      pick(picker, '', '');
      return;
    }
    const b = e.target.closest('[data-box] [role="radio"]');
    if (b) {
      pick(picker, b.closest('[data-box]').dataset.box === 'icons' ? 'builtin' : 'emoji', b.dataset.value);
      return;
    }
    if (e.target.closest('[data-upload]')) {
      field(picker, 'icon_image').click();
      return;
    }
    const chip = e.target.closest('.icon-picker-groups [data-group]');
    if (chip) jump(chip);
  });

  // jump scrolls the box under chip to its group, listing them all again after a search.
  async function jump(chip) {
    const panel = chip.closest('[role="tabpanel"]');
    const search = panel.querySelector('[data-search]');
    if (search.value !== '') {
      search.value = '';
      if (!(await show(panel, ''))) return;
    }
    const box = panel.querySelector('[data-box]');
    const section = box.querySelector(`section[data-group="${CSS.escape(chip.dataset.group)}"]`);
    if (section) box.scrollTop = section.offsetTop;
  }
})();
