// Minimal ISO/IEC 18004 Byte-mode QR encoder (Versions 1-10, ECC Level L, Mask 0) for zero-dependency inline SVG QR codes.
const VERSIONS = [
  null,
  { size: 21, dataBytes: 19, ecBytes: 7, g1: [1, 19], g2: null, align: [] },
  { size: 25, dataBytes: 34, ecBytes: 10, g1: [1, 34], g2: null, align: [6, 18] },
  { size: 29, dataBytes: 55, ecBytes: 15, g1: [1, 55], g2: null, align: [6, 22] },
  { size: 33, dataBytes: 80, ecBytes: 20, g1: [1, 80], g2: null, align: [6, 26] },
  { size: 37, dataBytes: 108, ecBytes: 26, g1: [1, 108], g2: null, align: [6, 30] },
  { size: 41, dataBytes: 136, ecBytes: 18, g1: [2, 68], g2: null, align: [6, 34] },
  { size: 45, dataBytes: 156, ecBytes: 20, g1: [2, 78], g2: null, align: [6, 22, 38] },
  { size: 49, dataBytes: 194, ecBytes: 24, g1: [2, 97], g2: null, align: [6, 24, 42] },
  { size: 53, dataBytes: 232, ecBytes: 30, g1: [2, 116], g2: null, align: [6, 26, 46] },
  { size: 57, dataBytes: 274, ecBytes: 18, g1: [2, 68], g2: [2, 69], align: [6, 28, 50] },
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

function headerBytesForVersion(ver) {
  return ver >= 10 ? 3 : 2;
}

function selectVersion(byteLen) {
  for (let ver = 1; ver < VERSIONS.length; ver++) {
    if (byteLen + headerBytesForVersion(ver) <= VERSIONS[ver].dataBytes) return ver;
  }
  const maxVer = VERSIONS.length - 1;
  const maxBytes = VERSIONS[maxVer].dataBytes - headerBytesForVersion(maxVer);
  throw new Error(`QR payload exceeds maximum capacity (${byteLen} > ${maxBytes} bytes)`);
}

function packDataBytes(bytes, ver, dataBytes) {
  const bits = [];
  const push = (val, n) => {
    for (let i = n - 1; i >= 0; i--) bits.push((val >> i) & 1);
  };
  push(0b0100, 4);
  push(bytes.length, ver >= 10 ? 16 : 8);
  for (const b of bytes) push(b, 8);
  for (let i = 0; i < 4 && bits.length < dataBytes * 8; i++) bits.push(0);
  while (bits.length % 8 !== 0) bits.push(0);

  const data = [];
  for (let i = 0; i < bits.length; i += 8) {
    let b = 0;
    for (let j = 0; j < 8; j++) b = (b << 1) | bits[i + j];
    data.push(b);
  }
  let padEven = true;
  while (data.length < dataBytes) {
    data.push(padEven ? 0xec : 0x11);
    padEven = !padEven;
  }
  return data;
}

function interleaveCodewords(data, spec) {
  const groups = spec.g2 ? [spec.g1, spec.g2] : [spec.g1];
  const dataBlocks = [];
  const ecBlocks = [];
  let offset = 0;
  for (const [count, size] of groups) {
    for (let b = 0; b < count; b++) {
      const chunk = data.slice(offset, offset + size);
      offset += size;
      dataBlocks.push(chunk);
      ecBlocks.push(rsRemainder(chunk, spec.ecBytes));
    }
  }
  const maxBlockSize = Math.max(...dataBlocks.map((b) => b.length));
  const codewords = [];
  for (let i = 0; i < maxBlockSize; i++) {
    for (const blk of dataBlocks) if (i < blk.length) codewords.push(blk[i]);
  }
  for (let i = 0; i < spec.ecBytes; i++) {
    for (const ec of ecBlocks) codewords.push(ec[i]);
  }
  return codewords;
}

function versionInfoBits(version) {
  let d = version << 12;
  for (let i = 5; i >= 0; i--) {
    if ((d >> (i + 12)) & 1) d ^= 0x1f25 << i;
  }
  return (version << 12) | d;
}

function drawFinderPatterns(n, setFn) {
  for (const [fr, fc] of [[0, 0], [0, n - 7], [n - 7, 0]]) {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) {
        const inBox = dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6;
        const dark = inBox && (dr === 0 || dr === 6 || dc === 0 || dc === 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4));
        setFn(fr + dr, fc + dc, dark);
      }
    }
  }
}

function drawAlignmentPattern(ar, ac, setFn) {
  for (let dr = -2; dr <= 2; dr++) {
    for (let dc = -2; dc <= 2; dc++) {
      setFn(ar + dr, ac + dc, Math.max(Math.abs(dr), Math.abs(dc)) !== 1);
    }
  }
}

function drawAlignmentPatterns(n, align, setFn) {
  for (const ar of align) {
    for (const ac of align) {
      const overlapsFinder = (ar <= 8 && ac <= 8) || (ar <= 8 && ac >= n - 9) || (ar >= n - 9 && ac <= 8);
      if (!overlapsFinder) drawAlignmentPattern(ar, ac, setFn);
    }
  }
}

function drawFormatAndVersion(n, ver, setFn) {
  for (let i = 8; i < n - 8; i++) {
    setFn(6, i, i % 2 === 0);
    setFn(i, 6, i % 2 === 0);
  }
  const fmtBit = (i) => ((FORMAT_L_MASK0 >> i) & 1) === 1;
  for (let i = 0; i <= 5; i++) setFn(8, i, fmtBit(14 - i));
  setFn(8, 7, fmtBit(8));
  setFn(8, 8, fmtBit(7));
  setFn(7, 8, fmtBit(6));
  for (let i = 0; i <= 5; i++) setFn(5 - i, 8, fmtBit(5 - i));
  for (let i = 0; i < 8; i++) setFn(8, n - 1 - i, fmtBit(i));
  for (let i = 0; i < 7; i++) setFn(n - 7 + i, 8, fmtBit(14 - i));
  setFn(n - 8, 8, true);

  if (ver >= 7) {
    const vBits = versionInfoBits(ver);
    for (let i = 0; i < 18; i++) {
      const dark = ((vBits >> i) & 1) === 1;
      const a = Math.floor(i / 3);
      const b = n - 11 + (i % 3);
      setFn(a, b, dark);
      setFn(b, a, dark);
    }
  }
}

function readCodewordBit(codewords, bitIdx) {
  if (bitIdx >= codewords.length * 8) return false;
  return ((codewords[bitIdx >> 3] >> (7 - (bitIdx & 7))) & 1) === 1;
}

function placeColumnPair(grid, reserved, codewords, right, up, bitIdx) {
  const n = grid.length;
  for (let step = 0; step < n; step++) {
    const r = up ? n - 1 - step : step;
    for (const c of [right, right - 1]) {
      if (reserved[r][c]) continue;
      const bit = readCodewordBit(codewords, bitIdx++);
      grid[r][c] = (r + c) % 2 === 0 ? !bit : bit;
    }
  }
  return bitIdx;
}

function placeDataBits(grid, reserved, codewords) {
  const n = grid.length;
  let bitIdx = 0;
  let up = true;
  let right = n - 1;
  while (right >= 1) {
    if (right === 6) right = 5;
    bitIdx = placeColumnPair(grid, reserved, codewords, right, up, bitIdx);
    up = !up;
    right -= 2;
  }
}

export function encodeQrMatrix(text) {
  const bytes = new TextEncoder().encode(text);
  const ver = selectVersion(bytes.length);
  const spec = VERSIONS[ver];
  const data = packDataBytes(bytes, ver, spec.dataBytes);
  const codewords = interleaveCodewords(data, spec);

  const n = spec.size;
  const grid = Array.from({ length: n }, () => new Array(n).fill(false));
  const reserved = Array.from({ length: n }, () => new Array(n).fill(false));
  const setFn = (r, c, dark) => {
    if (r >= 0 && r < n && c >= 0 && c < n) {
      grid[r][c] = dark;
      reserved[r][c] = true;
    }
  };

  drawFinderPatterns(n, setFn);
  drawAlignmentPatterns(n, spec.align, setFn);
  drawFormatAndVersion(n, ver, setFn);
  placeDataBits(grid, reserved, codewords);
  return grid;
}

