// Tworzy najmniejsze poprawne archiwum PMTiles v3 (jeden pusty kafelek MVT 0/0/0) dla testów smoke.
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const outDir = join(import.meta.dirname, 'generated');
const metadata = Buffer.from(JSON.stringify({ name: 'smoke', vector_layers: [] }));
const tile = Buffer.from([0x1a, 0x05, 0x0a, 0x01, 0x78, 0x78, 0x02]); // warstwa "x" bez obiektów
const rootDir = Buffer.from([1, 0, 1, tile.length, 1]); // 1 wpis: tileId 0, runLength 1, długość, offset 0

const header = Buffer.alloc(127);
header.write('PMTiles', 0);
header[7] = 3;
const u64 = (pos, value) => header.writeBigUInt64LE(BigInt(value), pos);
const metaOffset = 127 + rootDir.length;
const tileOffset = metaOffset + metadata.length;
u64(8, 127);
u64(16, rootDir.length);
u64(24, metaOffset);
u64(32, metadata.length);
u64(40, tileOffset); // brak katalogów-liści
u64(56, tileOffset);
u64(64, tile.length);
u64(72, 1);
u64(80, 1);
u64(88, 1);
header[96] = 1; // clustered
header[97] = 1; // katalogi bez kompresji
header[98] = 1; // kafelki bez kompresji
header[99] = 1; // MVT
header.writeInt32LE(-1800000000, 102);
header.writeInt32LE(-850000000, 106);
header.writeInt32LE(1800000000, 110);
header.writeInt32LE(850000000, 114);

mkdirSync(outDir, { recursive: true });
writeFileSync(join(outDir, 'smoke.pmtiles'), Buffer.concat([header, rootDir, metadata, tile]));
