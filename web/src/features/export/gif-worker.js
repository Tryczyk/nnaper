// Dedicated Web Worker for GIF89a palette quantization & LZW encoding

class Gif89aEncoder {
  constructor(width, height, frames) {
    this.width = width;
    this.height = height;
    this.frames = frames;
    this.palette = [];
    this.colorMap = new Map();
  }

  buildPalette() {
    const colorCounts = new Map();
    for (let f = 0; f < this.frames.length; f++) {
      const d = this.frames[f].data;
      for (let i = 0; i < d.length; i += 8) {
        const key = ((d[i] & 0xf8) << 16) | ((d[i + 1] & 0xf8) << 8) | (d[i + 2] & 0xf8);
        colorCounts.set(key, (colorCounts.get(key) || 0) + 1);
      }
    }
    const sorted = Array.from(colorCounts.entries()).sort((a, b) => b[1] - a[1]);
    const palette = [[9, 13, 22]];
    for (let i = 0; i < sorted.length && palette.length < 256; i++) {
      const rgb = sorted[i][0];
      const r = (rgb >> 16) & 0xff;
      const g = (rgb >> 8) & 0xff;
      const b = rgb & 0xff;
      if (r === 9 && g === 13 && b === 22) continue;
      palette.push([r, g, b]);
    }
    while (palette.length < 256) palette.push([0, 0, 0]);
    this.palette = palette;
  }

  findNearestColor(r, g, b) {
    const key = ((r & 0xf8) << 16) | ((g & 0xf8) << 8) | (b & 0xf8);
    if (this.colorMap.has(key)) return this.colorMap.get(key);
    let bestIdx = 0;
    let minDiff = Infinity;
    for (let i = 0; i < this.palette.length; i++) {
      const p = this.palette[i];
      const diff = (r - p[0]) ** 2 + (g - p[1]) ** 2 + (b - p[2]) ** 2;
      if (diff < minDiff) {
        minDiff = diff;
        bestIdx = i;
        if (diff === 0) break;
      }
    }
    this.colorMap.set(key, bestIdx);
    return bestIdx;
  }

  encode() {
    this.buildPalette();
    this.colorMap.clear();
    const bytes = [
      0x47, 0x49, 0x46, 0x38, 0x39, 0x61,
      this.width & 0xff, (this.width >> 8) & 0xff,
      this.height & 0xff, (this.height >> 8) & 0xff,
      0xf7, 0x00, 0x00
    ];

    for (let i = 0; i < 256; i++) {
      bytes.push(this.palette[i][0], this.palette[i][1], this.palette[i][2]);
    }

    bytes.push(
      0x21, 0xff, 0x0b, 0x4e, 0x45, 0x54, 0x53, 0x43, 0x41, 0x50, 0x45,
      0x32, 0x2e, 0x30, 0x03, 0x01, 0x00, 0x00, 0x00
    );

    const pixelCount = this.width * this.height;
    const indexed = new Uint8Array(pixelCount);

    for (let f = 0; f < this.frames.length; f++) {
      const frame = this.frames[f];
      bytes.push(
        0x21, 0xf9, 0x04, 0x04,
        frame.delay & 0xff, (frame.delay >> 8) & 0xff, 0x00, 0x00,
        0x2c, 0x00, 0x00, 0x00, 0x00,
        this.width & 0xff, (this.width >> 8) & 0xff,
        this.height & 0xff, (this.height >> 8) & 0xff,
        0x00
      );
      const d = frame.data;
      for (let p = 0, i = 0; p < pixelCount; p++, i += 4) {
        indexed[p] = this.findNearestColor(d[i], d[i + 1], d[i + 2]);
      }
      this.writeLzwData(bytes, indexed, 8);
    }

    bytes.push(0x3b);
    return new Uint8Array(bytes);
  }

  writeLzwData(bytes, indices, minCodeSize) {
    bytes.push(minCodeSize);
    const clearCode = 1 << minCodeSize;
    const eoiCode = clearCode + 1;
    let nextCode = clearCode + 2;
    let codeSize = minCodeSize + 1;
    let curAccum = 0;
    let curBits = 0;
    const packet = [];

    const writePacket = () => {
      bytes.push(packet.length);
      for (let i = 0; i < packet.length; i++) bytes.push(packet[i]);
      packet.length = 0;
    };

    const outputCode = (code) => {
      curAccum |= code << curBits;
      curBits += codeSize;
      while (curBits >= 8) {
        packet.push(curAccum & 0xff);
        if (packet.length === 254) writePacket();
        curAccum >>= 8;
        curBits -= 8;
      }
    };

    outputCode(clearCode);
    const table = new Map();
    let prefix = indices[0];

    for (let i = 1; i < indices.length; i++) {
      const k = indices[i];
      const key = (prefix << 8) | k;
      const found = table.get(key);
      if (found !== undefined) {
        prefix = found;
      } else {
        outputCode(prefix);
        if (nextCode < 4096) {
          table.set(key, nextCode++);
          if (nextCode > (1 << codeSize) && codeSize < 12) codeSize++;
        } else {
          outputCode(clearCode);
          table.clear();
          codeSize = minCodeSize + 1;
          nextCode = clearCode + 2;
        }
        prefix = k;
      }
    }

    outputCode(prefix);
    outputCode(eoiCode);
    if (curBits > 0) packet.push(curAccum & 0xff);
    if (packet.length > 0) writePacket();
    bytes.push(0x00);
  }
}

self.onmessage = (e) => {
  try {
    const { width, height, frames, maxBytes, durSec } = e.data;
    const wrapped = frames.map((f) => ({ data: new Uint8ClampedArray(f.buffer), delay: f.delay }));
    const encoder = new Gif89aEncoder(width, height, wrapped);
    let bytes = encoder.encode();

    if (maxBytes > 0 && bytes.length > maxBytes && encoder.frames.length > 15) {
      for (let attempt = 0; attempt < 2 && bytes.length > maxBytes && encoder.frames.length > 15; attempt++) {
        const lastHold = encoder.frames[encoder.frames.length - 1];
        const anim = encoder.frames.slice(0, -1);
        const ratio = maxBytes / bytes.length;
        const targetCount = Math.max(10, Math.floor(anim.length * ratio * 0.93));
        if (targetCount >= anim.length) break;
        const delayHund = Math.max(2, Math.round((durSec * 100) / targetCount));
        const downsampled = [];
        for (let k = 0; k < targetCount; k++) {
          const srcIdx = Math.round((k * (anim.length - 1)) / (targetCount - 1));
          downsampled.push({ data: anim[srcIdx].data, delay: delayHund });
        }
        downsampled.push(lastHold);
        encoder.frames = downsampled;
        bytes = encoder.encode();
      }
    }

    self.postMessage({ ok: true, buffer: bytes.buffer }, [bytes.buffer]);
  } catch (err) {
    self.postMessage({ ok: false, error: err.message || 'GIF encoding failed' });
  }
};
