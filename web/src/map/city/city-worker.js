import { VectorTile } from '@mapbox/vector-tile';
import Pbf from 'pbf';
import { PMTiles } from 'pmtiles';
import { buildCityTile, EXTENT } from './city-mesh.js';

let sources = null;
const aborts = new Map();

/** Źródło PMTiles bez pamięci podręcznej HTTP: Chromium zgłasza błąd przy żądaniach Range. */
class RangeSource {
  constructor(url) {
    this.url = url;
  }

  getKey() {
    return this.url;
  }

  async getBytes(offset, length, signal) {
    const res = await fetch(this.url, { headers: { Range: `bytes=${offset}-${offset + length - 1}` }, signal, cache: 'no-store' });
    if (res.status !== 206) {
      await res.body?.cancel();
      throw new Error(`PMTiles: HTTP ${res.status}`);
    }
    return { data: await res.arrayBuffer(), etag: res.headers.get('ETag') || undefined };
  }
}

function openSources({ pmtilesUrl, tileJsonUrl }) {
  const list = [];
  if (pmtilesUrl) {
    const archive = new PMTiles(new RangeSource(pmtilesUrl));
    list.push(async (z, x, y, signal) => (await archive.getZxy(z, x, y, signal))?.data || null);
  }
  if (tileJsonUrl) {
    let template = null;
    list.push(async (z, x, y, signal) => {
      if (!template) {
        const res = await fetch(tileJsonUrl, { signal });
        if (!res.ok) throw new Error(`TileJSON: HTTP ${res.status}`);
        template = (await res.json()).tiles[0];
      }
      const res = await fetch(template.replace('{z}', z).replace('{x}', x).replace('{y}', y), { signal });
      if (res.status === 404 || res.status === 204) return null;
      if (!res.ok) throw new Error(`Kafelek: HTTP ${res.status}`);
      return res.arrayBuffer();
    });
  }
  return list;
}

async function readTile({ z, x, y }, signal) {
  let failure = null;
  for (const read of sources) {
    try {
      const data = await read(z, x, y, signal);
      if (data?.byteLength) return data;
    } catch (err) {
      if (signal.aborted) throw err;
      failure = err;
    }
  }
  if (failure) throw failure;
  return null;
}

self.onmessage = async ({ data: msg }) => {
  if (msg.type === 'init') {
    sources = openSources(msg);
    return;
  }
  if (msg.type === 'cancel') {
    aborts.get(msg.key)?.abort();
    return;
  }
  const ctrl = new AbortController();
  aborts.set(msg.key, ctrl);
  try {
    const bytes = await readTile(msg, ctrl.signal);
    if (ctrl.signal.aborted) throw new Error('aborted');
    const lat = Math.atan(Math.sinh(Math.PI * (1 - (2 * (msg.y + 0.5)) / 2 ** msg.z)));
    const metersPerUnit = (40075016.686 * Math.cos(lat)) / 2 ** msg.z / EXTENT;
    const tile = buildCityTile(bytes ? new VectorTile(new Pbf(new Uint8Array(bytes))).layers : {}, metersPerUnit);
    self.postMessage({ key: msg.key, tile, metersPerUnit }, [tile.vertices, tile.indices.buffer, tile.trees.buffer, tile.cars.buffer, tile.lamps.buffer, tile.streets.buffer]);
  } catch (err) {
    self.postMessage({ key: msg.key, error: ctrl.signal.aborted ? 'aborted' : String(err?.message || err) });
  } finally {
    aborts.delete(msg.key);
  }
};
