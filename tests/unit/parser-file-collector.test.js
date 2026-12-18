import { describe, expect, it } from 'vitest';
import {
  combineFilesIntoSingleBlob,
  formatBytes,
  formatTime,
  shouldIgnoreImportFile
} from '../../web/src/features/parser/parser-file-collector.js';

function makeTestFile(content) {
  const bytes = new TextEncoder().encode(content);
  const wrap = (u8) => {
    const blob = new Blob([u8], { type: 'text/plain' });
    blob.text = async () => new TextDecoder().decode(u8);
    blob.arrayBuffer = async () => u8.buffer.slice(u8.byteOffset, u8.byteOffset + u8.byteLength);
    blob.slice = (start = 0, end = u8.length) => wrap(u8.slice(start, end));
    return blob;
  };
  return wrap(bytes);
}

function readBlobAsText(blob) {
  if (typeof blob.text === 'function') return blob.text();
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ''));
    reader.onerror = () => reject(reader.error || new Error('FileReader failed'));
    reader.readAsText(blob);
  });
}

describe('parser/parser-file-collector', () => {
  it('formats byte sizes and durations in MM:SS / HH:MM:SS', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(2048)).toBe('2.0 KB');
    expect(formatTime(65)).toBe('01:05');
    expect(formatTime(3665)).toBe('01:01:05');
  });

  it('ignores hidden files and Thumbs.db', () => {
    expect(shouldIgnoreImportFile('.DS_Store')).toBe(true);
    expect(shouldIgnoreImportFile('Thumbs.db')).toBe(true);
    expect(shouldIgnoreImportFile('track.nmea')).toBe(false);
  });

  it('combines CSV batches while stripping subsequent header lines', async () => {
    const f1 = makeTestFile('timestamp_utc,lat,lon\n2026-06-01 10:00:00,54.35,18.64\n');
    const f2 = makeTestFile('timestamp_utc,lat,lon\n2026-06-01 10:00:05,54.36,18.65\n');
    const res = await combineFilesIntoSingleBlob([
      { name: 'a.csv', file: f1 },
      { name: 'b.csv', file: f2 }
    ]);
    const text = await readBlobAsText(res.blob);
    const headerCount = text.split('timestamp_utc,lat,lon').length - 1;
    expect(headerCount).toBe(1);
    expect(text).toContain('2026-06-01 10:00:00,54.35,18.64');
    expect(text).toContain('2026-06-01 10:00:05,54.36,18.65');
  });

  it('wraps combined GPX track segments and rejects mixed formats', async () => {
    const gpx1 = makeTestFile('<gpx><trk><name>1</name></trk></gpx>');
    const gpx2 = makeTestFile('<gpx><trk><name>2</name></trk></gpx>');
    const out = await combineFilesIntoSingleBlob([
      { name: 'one.gpx', file: gpx1 },
      { name: 'two.gpx', file: gpx2 }
    ]);
    const xml = await readBlobAsText(out.blob);
    expect(xml).toContain('<name>1</name>');
    expect(xml).toContain('<name>2</name>');

    await expect(
      combineFilesIntoSingleBlob([
        { name: 'a.csv', file: gpx1 },
        { name: 'b.nmea', file: gpx2 }
      ])
    ).rejects.toThrow();
  });
});
