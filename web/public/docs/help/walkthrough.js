const dlg = document.createElement('dialog');
dlg.className = 'lightbox';
dlg.innerHTML = '<img alt=""><div class="lb-bar"><span class="lb-cap"></span><button type="button">Close (Esc)</button></div>';
document.body.appendChild(dlg);
const lbImg = dlg.querySelector('img');
const lbCap = dlg.querySelector('.lb-cap');
dlg.querySelector('button').addEventListener('click', () => dlg.close());
dlg.addEventListener('click', (e) => { if (e.target === dlg) dlg.close(); });
document.addEventListener('click', (e) => {
  const img = e.target.closest('figure img');
  if (!img) return;
  lbImg.src = img.src;
  lbImg.alt = img.alt;
  lbCap.textContent = img.closest('figure')?.querySelector('figcaption')?.textContent?.trim() ?? img.alt;
  dlg.showModal();
});
