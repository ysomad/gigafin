// Turns privacy mode on before the page is drawn, so amounts never show unblurred: the
// bundle is loaded blocking in <head>, see kit.Layout. See web/js/app.js.
try {
  if (localStorage.getItem('privacy') === '1') document.documentElement.classList.add('private');
} catch {}
