// Minimal ISO/IEC 18004 Byte-mode QR encoder (Versions 1-6, ECC Level L, Mask 0) for zero-dependency inline SVG QR codes.
const VERSIONS = [
  null,
  { size: 21, dataBytes: 19, ecBytes: 7, blocks: 1, align: [] },
  { size: 25, dataBytes: 34, ecBytes: 10, blocks: 1, align: [6, 18] },
  { size: 29, dataBytes: 55, ecBytes: 15, blocks: 1, align: [6, 22] },
  { size: 33, dataBytes: 80, ecBytes: 20, blocks: 1, align: [6, 26] },
  { size: 37, dataBytes: 108, ecBytes: 26, blocks: 1, align: [6, 30] },
  { size: 41, dataBytes: 136, ecBytes: 18, blocks: 2, align: [6, 34] },
];

// Format info bits for ECC Level L (01) + Mask 0 (000) -> 0x77c4
const FORMAT_L_MASK0 = 0x77c4;

function gfMul(a, b) {
  let res = 0;
  let x = a;
  let y = b;
  while (y > 0) {
    if (y & 1) res ^= x;
    x = (x << 1) ^ (x & 0x80 ? 0x11d : 0);
    y >>= 1;
  }
  return res;
}

function rsGenerator(degree) {
  let poly = [1];
  let root = 1;
  for (let i = 0; i < degree; i++) {
    const next = new Array(poly.length + 1).fill(0);
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], root);
    }
    poly = next;
    root = gfMul(root, 2);
  }
  return poly;
}

function rsRemainder(data, ecLen) {
  const gen = rsGenerator(ecLen);
  const rem = new Array(ecLen).fill(0);
  for (const byte of data) {
    const factor = byte ^ rem[0];
    rem.shift();
    rem.push(0);
    for (let i = 0; i < ecLen; i++) rem[i] ^= gfMul(gen[i + 1], factor);
  }
  return rem;
}

export function encodeQrMatrix(text) {
  const bytes = new TextEncoder().encode(text);
  let ver = 1;
  while (ver < VERSIONS.length && bytes.length + 2 > VERSIONS[ver].dataBytes) ver++;
  const spec = VERSIONS[Math.min(ver, VERSIONS.length - 1)];

  // Pack Byte-mode bitstream: 0100 + 8-bit length + data + 0000 terminator + 0xEC/0x11 pad bytes
  const bits = [];
  const push = (val, n) => {
    for (let i = n - 1; i >= 0; i--) bits.push((val >> i) & 1);
  };
  push(0b0100, 4);
  push(bytes.length, 8);
  for (const b of bytes) push(b, 8);
  for (let i = 0; i < 4 && bits.length < spec.dataBytes * 8; i++) bits.push(0);
  while (bits.length % 8 !== 0) bits.push(0);
  const data = [];
  for (let i = 0; i < bits.length; i += 8) {
    let b = 0;
    for (let j = 0; j < 8; j++) b = (b << 1) | bits[i + j];
    data.push(b);
  }
  for (let i = 0; data.length < spec.dataBytes; i++) data.push(i % 2 === 0 ? 0xec : 0x11);

  // Split into RS blocks & interleave
  const blockSize = spec.dataBytes / spec.blocks;
  const dataBlocks = [];
  const ecBlocks = [];
  for (let b = 0; b < spec.blocks; b++) {
    const chunk = data.slice(b * blockSize, (b + 1) * blockSize);
    dataBlocks.push(chunk);
    ecBlocks.push(rsRemainder(chunk, spec.ecBytes));
  }
  const codewords = [];
  for (let i = 0; i < blockSize; i++) for (let b = 0; b < spec.blocks; b++) codewords.push(dataBlocks[b][i]);
  for (let i = 0; i < spec.ecBytes; i++) for (let b = 0; b < spec.blocks; b++) codewords.push(ecBlocks[b][i]);

  const n = spec.size;
  const grid = Array.from({ length: n }, () => new Array(n).fill(false));
  const reserved = Array.from({ length: n }, () => new Array(n).fill(false));
  const setFn = (r, c, dark) => {
    if (r >= 0 && r < n && c >= 0 && c < n) {
      grid[r][c] = dark;
      reserved[r][c] = true;
    }
  };

  // Finder patterns + separators
  for (const [fr, fc] of [[0, 0], [0, n - 7], [n - 7, 0]]) {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) {
        const inBox = dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6;
        const dark = inBox && (dr === 0 || dr === 6 || dc === 0 || dc === 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4));
        setFn(fr + dr, fc + dc, dark);
      }
    }
  }
  // Alignment pattern (Versions 2-6)
  if (spec.align.length) {
    const c = spec.align[1];
    for (let dr = -2; dr <= 2; dr++) {
      for (let dc = -2; dc <= 2; dc++) {
        setFn(c + dr, c + dc, Math.max(Math.abs(dr), Math.abs(dc)) !== 1);
      }
    }
  }
  // Timing patterns
  for (let i = 8; i < n - 8; i++) {
    setFn(6, i, i % 2 === 0);
    setFn(i, 6, i % 2 === 0);
  }
  // Format info + dark module
  const fmtBit = (i) => ((FORMAT_L_MASK0 >> i) & 1) === 1;
  for (let i = 0; i <= 5; i++) setFn(8, i, fmtBit(14 - i));
  setFn(8, 7, fmtBit(8));
  setFn(8, 8, fmtBit(7));
  setFn(7, 8, fmtBit(6));
  for (let i = 0; i <= 5; i++) setFn(5 - i, 8, fmtBit(5 - i));
  for (let i = 0; i < 8; i++) setFn(8, n - 1 - i, fmtBit(i));
  for (let i = 0; i < 7; i++) setFn(n - 7 + i, 8, fmtBit(14 - i));
  setFn(n - 8, 8, true);

  // Place codewords in upward/downward 2-column zigzag with Mask 0 ((r + c) % 2 === 0)
  let bitIdx = 0;
  let up = true;
  let right = n - 1;
  while (right >= 1) {
    if (right === 6) right = 5;
    for (let step = 0; step < n; step++) {
      const r = up ? n - 1 - step : step;
      for (const c of [right, right - 1]) {
        if (reserved[r][c]) continue;
        const bit = bitIdx < codewords.length * 8 ? ((codewords[bitIdx >> 3] >> (7 - (bitIdx & 7))) & 1) === 1 : false;
        bitIdx++;
        grid[r][c] = (r + c) % 2 === 0 ? !bit : bit;
      }
    }
    up = !up;
    right -= 2;
  }
  return grid;
}

