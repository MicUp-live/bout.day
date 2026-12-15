// Syncs programmatic aria-invalid and aria-describedby with CSS :user-invalid so screen readers announce field errors
// only after user interaction, matching the visual state.
let announcer = null;
let announceTimer = null;
let announcedField = null;
const formSyncers = new WeakMap();

export function syncFieldAria(el) {
  const sync = el?.form ? formSyncers.get(el.form) : null;
  if (sync) sync(el, false);
}

function ensureAnnouncer() {
  if (announcer || typeof document === 'undefined') return announcer;
  announcer = document.createElement('div');
  announcer.setAttribute('aria-live', 'polite');
  announcer.classList.add('visually-hidden');
  document.body.append(announcer);
  return announcer;
}

function linkError(el, shown) {
  const errorId = el.dataset?.error;
  if (!errorId) return;
  const ids = (el.getAttribute('aria-describedby') || '')
    .split(/\s+/)
    .filter((id) => id && id !== errorId);
  if (shown) ids.push(errorId);
  if (ids.length) el.setAttribute('aria-describedby', ids.join(' '));
  else el.removeAttribute('aria-describedby');
}

function spokenText(node) {
  const copy = node.cloneNode(true);
  copy.querySelectorAll('[aria-hidden="true"]').forEach((n) => n.remove());
  copy.querySelectorAll('[role="img"][aria-label]').forEach((n) => n.replaceWith(`${n.getAttribute('aria-label')}: `));
  return copy.textContent.replace(/\s+/g, ' ').trim();
}

function announceError(el) {
  const error = el.dataset?.error ? document.getElementById(el.dataset.error) : null;
  const live = ensureAnnouncer();
  if (!error || !live) return;
  const label = el.labels?.[0] ? `${spokenText(el.labels[0])}: ` : '';
  clearTimeout(announceTimer);
  live.textContent = '';
  announcedField = el;
  announceTimer = setTimeout(() => {
    live.textContent = label + spokenText(error);
  }, 500);
}

export function attachFormValidationAria(form) {
  if (!form) return () => {};
  const supportsUserInvalid = typeof CSS !== 'undefined' && CSS.supports?.('selector(:user-invalid)');
  const flagged = new WeakSet();
  const announced = new WeakSet();
  const dirty = new WeakMap();

  const isInvalid = (el) => {
    if (supportsUserInvalid) return el.matches(':user-invalid');
    const st = dirty.get(el);
    return Boolean(st?.hasBlurred && st?.hasInteracted && !el.validity.valid);
  };

  const syncAria = (el, announce = false) => {
    if (!el?.matches?.('input, select, textarea')) return;
    const invalid = isInvalid(el);
    if (!supportsUserInvalid && dirty.get(el)?.hasBlurred) {
      el.classList.toggle('user-invalid-fallback', !el.validity.valid);
    }
    el.closest('.field')?.classList.toggle('is-invalid', invalid);
    if (invalid) {
      if (announce && !announced.has(el)) {
        announceError(el);
        announced.add(el);
      }
      el.setAttribute('aria-invalid', 'true');
      linkError(el, true);
      flagged.add(el);
    } else if (flagged.has(el) || el.getAttribute('aria-invalid') !== 'true') {
      el.setAttribute('aria-invalid', 'false');
      linkError(el, false);
      flagged.delete(el);
      announced.delete(el);
      if (announcedField === el && announcer) {
        clearTimeout(announceTimer);
        announcer.textContent = '';
      }
    }
  };

  form.querySelectorAll('input, select, textarea').forEach((el) => {
    el.setAttribute('aria-invalid', 'false');
  });

  const onBlur = (e) => {
    const el = e.target;
    if (!supportsUserInvalid && el?.matches?.('input, select, textarea')) {
      const st = dirty.get(el) || { hasInteracted: false, hasBlurred: false };
      st.hasBlurred = true;
      dirty.set(el, st);
    }
    syncAria(el, true);
  };
  const onInput = (e) => {
    const el = e.target;
    if (!supportsUserInvalid && el?.matches?.('input, select, textarea')) {
      const st = dirty.get(el) || { hasInteracted: false, hasBlurred: false };
      st.hasInteracted = true;
      dirty.set(el, st);
    }
    if (el?.hasAttribute?.('aria-invalid')) syncAria(el, false);
  };
  const onChange = (e) => syncAria(e.target, true);
  const onInvalid = (e) => {
    const el = e.target;
    if (!supportsUserInvalid && el?.matches?.('input, select, textarea')) {
      dirty.set(el, { hasInteracted: true, hasBlurred: true });
    }
    announced.add(el);
    syncAria(el, false);
  };
  const onReset = () => {
    setTimeout(() => {
      form.querySelectorAll('input, select, textarea').forEach((el) => {
        dirty.delete(el);
        el.classList.remove('user-invalid-fallback');
        syncAria(el, false);
      });
    });
  };

  formSyncers.set(form, syncAria);
  form.addEventListener('blur', onBlur, true);
  form.addEventListener('input', onInput);
  form.addEventListener('change', onChange, true);
  form.addEventListener('invalid', onInvalid, true);
  form.addEventListener('reset', onReset, true);

  return () => {
    formSyncers.delete(form);
    if (announcedField && form.contains(announcedField)) {
      clearTimeout(announceTimer);
      announcedField = null;
      if (announcer) announcer.textContent = '';
    }
    form.removeEventListener('blur', onBlur, true);
    form.removeEventListener('input', onInput);
    form.removeEventListener('change', onChange, true);
    form.removeEventListener('invalid', onInvalid, true);
    form.removeEventListener('reset', onReset, true);
  };
}
