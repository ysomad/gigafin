// A [data-icon-picker] picks the icon of a category form, see categories.iconPicker: a
// built-in icon in a color, an emoji or an uploaded image, held in its hidden inputs
// icon_kind and icon_value, its icon_color radios and its file input. A preview shows
// the icon picked, its default one without. The server lists the icons and emojis, a
// page at a time, and searches them, which htmx sends; here a pick checks its button.
(() => {
  // the image picked to upload as a data: URL, which the CSP lets show, unlike blob:
  const previews = new WeakMap();

  const field = (picker, name) => picker.querySelector(`input[name="${name}"]`);

  // render shows in the preview the icon picked: a copy of its button, b, for an icon or
  // an emoji, the image to upload or uploaded, or the default icon, which the button
  // removing an icon picks without one.
  function render(picker, b) {
    const kind = field(picker, 'icon_kind').value;
    let el;
    if ((kind === 'builtin' || kind === 'emoji') && b) {
      // an icon is sized by icon-picker.css
      el = b.firstElementChild?.cloneNode(true) ?? document.createTextNode(b.textContent);
      if (!(el instanceof SVGElement)) {
        const span = document.createElement('span');
        span.append(el);
        el = span;
      }
    } else if (kind === 'custom') {
      el = document.createElement('img');
      el.src = previews.get(picker) ?? picker.dataset.image;
      el.alt = '';
    } else {
      el = picker.querySelector('template[data-default]').content.cloneNode(true);
    }
    picker.querySelector('[data-preview]').replaceChildren(el);
    picker.querySelector('[data-clear]').hidden = kind === 'builtin' && field(picker, 'icon_value').value === picker.dataset.defaultIcon;
  }

  // dropImage forgets the image picked to upload, so the form does not send it.
  function dropImage(picker) {
    const file = field(picker, 'icon_image');
    if (file) file.value = '';
    previews.delete(picker);
  }

  function pick(picker, kind, value, b) {
    field(picker, 'icon_kind').value = kind;
    field(picker, 'icon_value').value = value;
    if (kind !== 'custom') dropImage(picker);
    for (const r of picker.querySelectorAll('[data-box] [role="radio"]')) {
      const box = r.closest('[data-box]').dataset.box;
      r.setAttribute('aria-checked', String(box === (kind === 'builtin' ? 'icons' : 'emojis') && r.dataset.value === value));
    }
    render(picker, b);
  }

  const pickerOf = el => el.closest?.('[data-icon-picker]');

  document.addEventListener('input', e => {
    const picker = pickerOf(e.target);
    if (!picker) return;
    // a custom color is the value of its radio, picked with it
    if (e.target.matches('[data-custom-color]')) {
      const radio = e.target.parentElement.querySelector('input[type="radio"]');
      radio.value = e.target.value;
      radio.checked = true;
      picker.querySelector('[data-preview]').style.setProperty('--icon-color', radio.value);
    }
  });

  // setColor checks the radio of color c, the custom one for a color not listed.
  function setColor(picker, c) {
    const radios = [...picker.querySelectorAll('input[name="icon_color"]')];
    let radio = radios.find(r => r.value === c && !r.closest('label'));
    if (!radio) {
      radio = picker.querySelector('label input[name="icon_color"]');
      radio.value = c;
      picker.querySelector('[data-custom-color]').value = c;
    }
    radio.checked = true;
    picker.querySelector('[data-preview]').style.setProperty('--icon-color', c || 'var(--muted-foreground)');
  }

  // The color becomes that of the parent picked unless one is picked: while it is none
  // or the color of the parent before. The parent is a [data-select] of select.js, whose
  // options hold no color, so the picker lists the colors of the parents. A swap of the
  // parent field, by its kind, is a pick.
  function followParent(form) {
    const picker = form?.querySelector('[data-icon-picker]');
    const parent = form?.querySelector('input[name="parent"]');
    if (!picker || !parent) return;
    const c = JSON.parse(picker.dataset.parentColors || '{}')[parent.value] ?? '';
    if (c === picker.dataset.parentColor) return;
    const cur = form.querySelector('input[name="icon_color"]:checked')?.value ?? '';
    if (cur === '' || cur === picker.dataset.parentColor) setColor(picker, c);
    picker.dataset.parentColor = c;
  }
  document.addEventListener('htmx:after:settle', () => {
    for (const picker of document.querySelectorAll('[data-icon-picker]')) followParent(picker.closest('form'));
  });

  document.addEventListener('change', e => {
    if (e.target.closest('[data-select]')?.querySelector('input[name="parent"]')) followParent(e.target.form);
    const picker = pickerOf(e.target);
    if (!picker) return;
    if (e.target.name === 'icon_color') {
      picker.querySelector('[data-preview]').style.setProperty('--icon-color', e.target.value || 'var(--muted-foreground)');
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
      pick(picker, 'builtin', picker.dataset.defaultIcon);
      return;
    }
    const b = e.target.closest('[data-box] [role="radio"]');
    if (b) {
      pick(picker, b.closest('[data-box]').dataset.box === 'icons' ? 'builtin' : 'emoji', b.dataset.value, b);
      return;
    }
    if (e.target.closest('[data-upload]')) {
      field(picker, 'icon_image').click();
    }
  });

  // a new list, of a search or a group, shows from its top
  document.addEventListener('htmx:after:swap', e => {
    if (e.target.matches?.('[data-icon-picker] [data-box]')) e.target.scrollTop = 0;
  });
})();
