// Tworzy web/src/map/globe/city-lights.bin: punkty miast świata dla widoku globu.
// Źródło: kafelki OpenFreeMap / OpenMapTiles (© OpenStreetMap, ODbL). Format: int16 lon*180, int16 lat*360, uint8 ranga, uint8 0.
// Użycie: node scripts/map/generuj-swiatla-miast.mjs
import { writeFileSync } from 'node:fs';
import { VectorTile } from '@mapbox/vector-tile';
import Pbf from 'pbf';

const ZOOM = 5;
const { tiles: [template] } = await (await fetch('https://tiles.openfreemap.org/planet')).json();
const jobs = Array.from({ length: 4 ** ZOOM }, (_, i) => [i % 2 ** ZOOM, Math.floor(i / 2 ** ZOOM)]);
const cities = new Map();

async function worker() {
  for (let job = jobs.pop(); job; job = jobs.pop()) {
    const [x, y] = job;
    const res = await fetch(template.replace('{z}', ZOOM).replace('{x}', x).replace('{y}', y));
    if (!res.ok) throw new Error(`${ZOOM}/${x}/${y}: HTTP ${res.status}`);
    const places = new VectorTile(new Pbf(new Uint8Array(await res.arrayBuffer()))).layers.place;
    for (let i = 0; places && i < places.length; i++) {
      const f = places.feature(i);
      const { class: cls, rank } = f.properties;
      if (cls !== 'city' && cls !== 'town') continue;
      const [lon, lat] = f.toGeoJSON(x, y, ZOOM).geometry.coordinates;
      if (Math.abs(lon) > 180) continue;
      cities.set(`${Math.round(lon * 50)}/${Math.round(lat * 50)}`, [lon, lat, Math.min(255, Number(rank) || 20)]);
    }
  }
}
await Promise.all(Array.from({ length: 6 }, worker));

const list = [...cities.values()].sort((a, b) => a[2] - b[2] || a[0] - b[0]);
const out = Buffer.alloc(list.length * 6);
list.forEach(([lon, lat, rank], i) => {
  out.writeInt16LE(Math.round(lon * 180), i * 6);
  out.writeInt16LE(Math.round(lat * 360), i * 6 + 2);
  out.writeUInt8(rank, i * 6 + 4);
});
writeFileSync(new URL('../../web/src/map/globe/city-lights.bin', import.meta.url), out);
const ranks = {};
for (const c of list) ranks[c[2]] = (ranks[c[2]] || 0) + 1;
console.log(`${list.length} miast, ${out.length} B`, ranks);
