// A [data-icon-picker] picks the icon of a category form, see categories.iconPicker: a
// built-in icon in a color, an emoji or an uploaded image, held in its hidden inputs
// icon_kind and icon_value, its icon_color radios and its file input. A preview shows
// the icon picked, its default one without. The server lists the icons and emojis, a
// page at a time, and searches them; here a pick checks its button, and a search or the
// button of a group, which htmx sends, marks which of them is shown.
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
      el = b.firstElementChild?.cloneNode(true) ?? document.createTextNode(b.textContent);
      if (el instanceof SVGElement) {
        el.setAttribute('width', '32');
        el.setAttribute('height', '32');
      } else {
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
    // a search lists all groups
    if (e.target.matches('[data-search]')) {
      pressGroup(e.target.closest('[role="tabpanel"]').querySelector('.icon-picker-groups > button'));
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
      return;
    }
    // the button of a group lists its icons, all of them, not what was searched
    const group = e.target.closest('.icon-picker-groups > button');
    if (group) {
      pressGroup(group);
      group.closest('[role="tabpanel"]').querySelector('[data-search]').value = '';
    }
  });

  function pressGroup(button) {
    for (const g of button.parentElement.children) g.setAttribute('aria-pressed', String(g === button));
  }

  // a new list, of a search or a group, shows from its top
  document.addEventListener('htmx:after:swap', e => {
    if (e.target.matches?.('[data-icon-picker] [data-box]')) e.target.scrollTop = 0;
  });
})();
