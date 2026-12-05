import { encodeQrMatrix } from './qr.js';

export function QrCode({ value, size = 160, label = 'QR code' }) {
  const matrix = encodeQrMatrix(value);
  const n = matrix.length;
  const q = 2;
  const vb = n + q * 2;
  const rects = [];
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (matrix[r][c]) rects.push(`M${c + q},${r + q}h1v1h-1z`);
    }
  }
  return (
    <svg class="qr-svg" viewBox={`0 0 ${vb} ${vb}`} width={size} height={size} role="img" aria-label={label}>
      <rect width={vb} height={vb} fill="#fff" rx="1" />
      <path d={rects.join('')} fill="#000" />
    </svg>
  );
}
