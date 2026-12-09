export function onDialogLightDismiss(event) {
  if ('closedBy' in HTMLDialogElement.prototype) return;
  const dialog = event.currentTarget;
  if (event.target !== dialog) return;
  const rect = dialog.getBoundingClientRect();
  const inside =
    rect.top <= event.clientY &&
    event.clientY <= rect.top + rect.height &&
    rect.left <= event.clientX &&
    event.clientX <= rect.left + rect.width;
  if (!inside) dialog.close();
}

export function bindDialogLightDismiss(ref) {
  return (el) => {
    if (ref.current && ref.current !== el) {
      ref.current.removeEventListener('click', onDialogLightDismiss);
    }
    ref.current = el;
    if (el) el.addEventListener('click', onDialogLightDismiss);
  };
}
