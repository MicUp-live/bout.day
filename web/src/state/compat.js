// Safari 15.4 / Chrome 100 lack toReversed/toSorted, so fall back to a copy plus reverse/sort without patching Array.prototype.
export function copyReversed(arr) {
  return typeof arr.toReversed === 'function' ? arr.toReversed() : Array.from(arr).reverse();
}

export function copySorted(arr, cmp) {
  return typeof arr.toSorted === 'function' ? arr.toSorted(cmp) : Array.from(arr).sort(cmp);
}
