import { hash } from './city-mesh.js';

const CELL = 128;

/** Bez liści od listopada do marca (półkula północna). */
export function isLeafless(date = new Date()) {
  const m = date.getMonth();
  return m >= 10 || m <= 2;
}

function branch(ctx, x, y, angle, length, width, depth, seed) {
  const x2 = x + Math.cos(angle) * length;
  const y2 = y - Math.sin(angle) * length;
  ctx.lineWidth = width;
  ctx.beginPath();
  ctx.moveTo(x, y);
  ctx.lineTo(x2, y2);
  ctx.stroke();
  if (depth === 0) return;
  const count = depth > 3 ? 3 : 2;
  for (let i = 0; i < count; i++) {
    const spread = (i - (count - 1) / 2) * 0.62 + (hash(seed, i) - 0.5) * 0.42;
    branch(ctx, x2, y2, angle + spread, length * (0.68 + hash(seed, i + 9) * 0.16), Math.max(1.3, width * 0.66), depth - 1, seed * 3 + i + 1);
  }
}

function foliage(ctx, cx, cy, radius, squash, colors, seed) {
  for (let i = 0; i < 90; i++) {
    const a = hash(seed, i) * Math.PI * 2;
    const d = Math.sqrt(hash(seed + 1, i)) * radius;
    const y = Math.sin(a) * d * squash;
    ctx.fillStyle = colors[Math.min(colors.length - 1, Math.floor(((y / radius + 1) / 2) * colors.length))];
    ctx.beginPath();
    ctx.arc(cx + Math.cos(a) * d, cy + y, radius * (0.16 + hash(seed + 2, i) * 0.12), 0, Math.PI * 2);
    ctx.fill();
  }
}

/** Obrazki drzew: liściaste, iglaste oraz te same widziane z góry. */
export function drawTreeAtlas(leafless = isLeafless()) {
  const canvas = document.createElement('canvas');
  canvas.width = CELL * 4;
  canvas.height = CELL;
  const ctx = canvas.getContext('2d');
  if (!ctx) return null;
  ctx.lineCap = 'round';

  ctx.strokeStyle = leafless ? '#7d6a58' : '#5f4c3b';
  if (leafless) {
    branch(ctx, 64, 124, Math.PI / 2, 31, 6, 5, 5);
    ctx.save();
    ctx.beginPath();
    ctx.rect(CELL * 2, 0, CELL, CELL);
    ctx.clip();
    for (let i = 0; i < 9; i++) branch(ctx, CELL * 2 + 64, 64, (i / 9) * Math.PI * 2, 21, 3.4, 3, 31 + i);
    ctx.restore();
  } else {
    branch(ctx, 64, 124, Math.PI / 2, 34, 7, 2, 5);
    foliage(ctx, 64, 50, 40, 0.92, ['#8fa65f', '#7f9853', '#6c8547', '#58703c'], 3);
    foliage(ctx, CELL * 2 + 64, 64, 46, 1, ['#8fa65f', '#7f9853', '#6f8849'], 7);
  }

  for (let i = 0; i < 7; i++) {
    const y = 22 + i * 15;
    const half = 9 + i * 5.2;
    ctx.fillStyle = ['#5f7a58', '#547050', '#4a6648'][i % 3];
    ctx.beginPath();
    ctx.moveTo(CELL + 64, y - 20);
    ctx.lineTo(CELL + 64 + half, y + 9);
    ctx.lineTo(CELL + 64 - half, y + 9);
    ctx.fill();
  }
  ctx.fillStyle = '#4f4033';
  ctx.fillRect(CELL + 61, 118, 6, 9);
  foliage(ctx, CELL * 3 + 64, 64, 38, 1, ['#5f7a58', '#547050', '#4a6648'], 13);
  return canvas;
}
