import { localDateString } from '../../core/local-date.js';
import { escapeHtml } from '../../core/dom.js';
import { escapeXml, haversineKm, sanitizeCsvCell } from '../../core/geo.js';

export const SPEED_PALETTE = [
  { pct: 0.0, r: 6, g: 182, b: 212 },
  { pct: 0.08, r: 14, g: 165, b: 233 },
  { pct: 0.18, r: 16, g: 185, b: 129 },
  { pct: 0.32, r: 34, g: 197, b: 94 },
  { pct: 0.48, r: 132, g: 204, b: 22 },
  { pct: 0.64, r: 234, g: 179, b: 8 },
  { pct: 0.78, r: 249, g: 115, b: 22 },
  { pct: 0.9, r: 239, g: 68, b: 68 },
  { pct: 1.0, r: 225, g: 29, b: 72 }
];

const ALTITUDE_STOPS = [
  { pct: 0.0, r: 16, g: 185, b: 129 },
  { pct: 0.2, r: 132, g: 204, b: 22 },
  { pct: 0.4, r: 234, g: 179, b: 8 },
  { pct: 0.65, r: 249, g: 115, b: 22 },
  { pct: 0.85, r: 239, g: 68, b: 68 },
  { pct: 1.0, r: 168, g: 85, b: 247 }
];

export function hexToRgb(hex) {
  let c = String(hex || '#06b6d4').replace(/^#/, '');
  if (c.length === 3) c = c[0] + c[0] + c[1] + c[1] + c[2] + c[2];
  const num = parseInt(c, 16);
  if (Number.isNaN(num)) return [6, 182, 212];
  return [(num >> 16) & 255, (num >> 8) & 255, num & 255];
}

function sampleGradient(stops, ratio) {
  const clamped = Math.max(0, Math.min(1, ratio));
  for (let i = 0; i < stops.length - 1; i++) {
    const s0 = stops[i];
    const s1 = stops[i + 1];
    if (clamped >= s0.pct && clamped <= s1.pct) {
      const f = (clamped - s0.pct) / (s1.pct - s0.pct);
      return [
        Math.round(s0.r + (s1.r - s0.r) * f),
        Math.round(s0.g + (s1.g - s0.g) * f),
        Math.round(s0.b + (s1.b - s0.b) * f)
      ];
    }
  }
  const last = stops[stops.length - 1];
  return [last.r, last.g, last.b];
}

export function getTrackRgb(pt, options, stats) {
  const mode = options?.colorMode || 'speed';
  if (mode === 'altitude') {
    const span = Math.max(10, (stats?.maxAlt || 50) - (stats?.minAlt || 0));
    const alt = pt.altitude != null && !Number.isNaN(Number(pt.altitude)) ? Number(pt.altitude) : (stats?.minAlt || 0);
    return sampleGradient(ALTITUDE_STOPS, (alt - (stats?.minAlt || 0)) / span);
  }
  if (mode === 'single') return hexToRgb(options?.singleColor || '#06b6d4');
  const spd = (pt.color_speed !== undefined ? pt.color_speed : pt.speed_kmh) || 0;
  const maxV = Math.max(10, Number(stats?.maxSpeedKmh) || 100);
  return sampleGradient(SPEED_PALETTE, Math.pow(Math.max(0, Math.min(1, spd / maxV)), 0.85));
}

export function getTrackColor(pt, options, stats) {
  const [r, g, b] = getTrackRgb(pt, options, stats);
  return `rgb(${r}, ${g}, ${b})`;
}

export function getTrackHex(pt, options, stats) {
  const [r, g, b] = getTrackRgb(pt, options, stats);
  return `#${((1 << 24) + (r << 16) + (g << 8) + b).toString(16).slice(1)}`;
}

export function formatDuration(sec) {
  if (!sec || Number.isNaN(sec)) return '00:00:00';
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = Math.floor(sec % 60);
  return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

export function cleanAndSanitizeSpeeds(points) {
  if (!points?.length) return points || [];
  for (let i = 0; i < points.length; i++) {
    let spd = Number(points[i].speed_kmh) || 0;
    if (spd < 0) spd = 0;
    points[i].speed_kmh = spd;
  }
  for (let pass = 0; pass < 2; pass++) {
    for (let i = 0; i < points.length; i++) {
      const curr = points[i].speed_kmh;
      const prev = i > 0 ? points[i - 1].speed_kmh : curr;
      const next = i < points.length - 1 ? points[i + 1].speed_kmh : curr;
      const neighborAvg = (prev + next) / 2;
      if (curr > Math.max(prev, next) + 35 && curr > 50) {
        points[i].speed_kmh = neighborAvg;
      }
    }
  }
  return points;
}

export function optimizePointsForExport(points, scope) {
  if (!points || points.length < 5000 || scope === 'day') return points;
  const out = [points[0]];
  let stationaryCount = 0;
  for (let i = 1; i < points.length; i++) {
    const prev = out[out.length - 1];
    const curr = points[i];
    const isStationary = curr.speed_kmh < 1.0 && Math.abs(curr.lat - prev.lat) < 0.00008 && Math.abs(curr.lon - prev.lon) < 0.00008;
    if (isStationary) {
      stationaryCount++;
      const next = points[i + 1];
      const nextMoving = next && (next.speed_kmh >= 1.0 || Math.abs(next.lat - curr.lat) >= 0.00008);
      if (stationaryCount % 30 === 0 || nextMoving || i === points.length - 1) out.push(curr);
    } else {
      stationaryCount = 0;
      out.push(curr);
    }
  }
  return out;
}

export function computeLocationSpeeds(points, mode = 'max') {
  if (!points?.length) return;
  if (mode === 'last') {
    for (let i = 0; i < points.length; i++) points[i].color_speed = points[i].speed_kmh || 0;
    return;
  }
  const cosLat = Math.max(0.1, Math.cos((points[0].lat * Math.PI) / 180));
  const cellLat = 0.00045;
  const cellLon = cellLat / cosLat;
  const grid = new Map();

  for (let i = 0; i < points.length; i++) {
    const p = points[i];
    const key = `${Math.floor(p.lat / cellLat)}_${Math.floor(p.lon / cellLon)}`;
    let cell = grid.get(key);
    if (!cell) {
      cell = { maxSpeed: 0, sumMoving: 0, countMoving: 0, sumAll: 0, countAll: 0 };
      grid.set(key, cell);
    }
    const spd = p.speed_kmh || 0;
    if (spd > cell.maxSpeed) cell.maxSpeed = spd;
    cell.sumAll += spd;
    cell.countAll++;
    if (spd >= 2.0) { cell.sumMoving += spd; cell.countMoving++; }
  }

  for (const cell of grid.values()) {
    cell.avgSpeed = cell.countMoving > 0 ? cell.sumMoving / cell.countMoving : cell.sumAll / Math.max(1, cell.countAll);
  }

  for (let i = 0; i < points.length; i++) {
    const p = points[i];
    const ci = Math.floor(p.lat / cellLat);
    const cj = Math.floor(p.lon / cellLon);
    if (mode === 'max') {
      let maxV = p.speed_kmh || 0;
      for (let di = -1; di <= 1; di++) {
        for (let dj = -1; dj <= 1; dj++) {
          const n = grid.get(`${ci + di}_${cj + dj}`);
          if (n && n.maxSpeed > maxV) maxV = n.maxSpeed;
        }
      }
      p.color_speed = maxV;
    } else {
      let sumV = 0;
      let countV = 0;
      for (let di = -1; di <= 1; di++) {
        for (let dj = -1; dj <= 1; dj++) {
          const n = grid.get(`${ci + di}_${cj + dj}`);
          if (n) { sumV += n.avgSpeed; countV++; }
        }
      }
      p.color_speed = countV > 0 ? sumV / countV : (p.speed_kmh || 0);
    }
  }
}

export function splitIntoContiguousSegments(points) {
  if (!points?.length) return [];
  const segments = [];
  let currentSeg = [points[0]];
  let prevTime = points[0].timestamp ? Date.parse(points[0].timestamp) : NaN;
  let prevDate = points[0].timestamp ? localDateString(points[0].timestamp) : '';

  for (let i = 1; i < points.length; i++) {
    const prev = points[i - 1];
    const curr = points[i];
    const currTime = curr.timestamp ? Date.parse(curr.timestamp) : NaN;
    const dtSec = Number.isNaN(prevTime) || Number.isNaN(currTime) ? 0 : Math.abs(currTime - prevTime) / 1000;
    const dKm = haversineKm(prev.lat, prev.lon, curr.lat, curr.lon);
    const currDate = curr.timestamp ? localDateString(curr.timestamp) : '';
    const dateChanged = Boolean(prevDate && currDate && prevDate !== currDate);

    if (dateChanged || dtSec > 180 || dKm > 1.5 || (dtSec > 60 && dKm > 0.8)) {
      segments.push(currentSeg);
      currentSeg = [curr];
    } else {
      currentSeg.push(curr);
    }
    prevTime = currTime;
    prevDate = currDate;
  }
  segments.push(currentSeg);
  return segments;
}

export function computeRouteStats(points, segments) {
  if (!points?.length) {
    return { count: 0, totalDistanceKm: 0, durationSeconds: 0, avgSpeedKmh: 0, maxSpeedKmh: 0, minAlt: 0, maxAlt: 0, startTime: null, endTime: null, bounds: [0, 0, 0, 0] };
  }
  let dist = 0;
  let minLat = points[0].lat;
  let maxLat = points[0].lat;
  let minLon = points[0].lon;
  let maxLon = points[0].lon;
  let minAlt = Infinity;
  let maxAlt = -Infinity;
  let maxSpeed = 0;
  const movingSpeeds = [];

  for (const p of points) {
    if (p.lat < minLat) minLat = p.lat;
    if (p.lat > maxLat) maxLat = p.lat;
    if (p.lon < minLon) minLon = p.lon;
    if (p.lon > maxLon) maxLon = p.lon;
    const s = p.speed_kmh || 0;
    if (s > maxSpeed) maxSpeed = s;
    if (s > 5) movingSpeeds.push(s);
    if (p.altitude != null && !Number.isNaN(Number(p.altitude))) {
      const a = Number(p.altitude);
      if (a < minAlt) minAlt = a;
      if (a > maxAlt) maxAlt = a;
    }
  }

  if (movingSpeeds.length >= 20) {
    movingSpeeds.sort((a, b) => a - b);
    const p995 = movingSpeeds[Math.min(movingSpeeds.length - 1, Math.floor(movingSpeeds.length * 0.995))];
    if (maxSpeed > p995 + 15) maxSpeed = Math.round(p995 + 5);
  }

  const segList = segments || splitIntoContiguousSegments(points);
  let drivingSeconds = 0;
  for (const seg of segList) {
    let stationaryRun = 0;
    let prevT = seg[0]?.timestamp ? Date.parse(seg[0].timestamp) : NaN;
    for (let j = 1; j < seg.length; j++) {
      dist += haversineKm(seg[j - 1].lat, seg[j - 1].lon, seg[j].lat, seg[j].lon);
      const currT = seg[j].timestamp ? Date.parse(seg[j].timestamp) : NaN;
      if (!Number.isNaN(prevT) && !Number.isNaN(currT)) {
        const dt = (currT - prevT) / 1000;
        if (dt > 0 && dt <= 180) {
          if ((seg[j].speed_kmh || 0) > 2 || (seg[j - 1].speed_kmh || 0) > 2) {
            stationaryRun = 0;
            drivingSeconds += dt;
          } else {
            stationaryRun += dt;
            if (stationaryRun <= 180) drivingSeconds += dt;
          }
        }
      }
      prevT = currT;
    }
  }

  if (minAlt === Infinity) minAlt = 0;
  if (maxAlt === -Infinity) maxAlt = 50;
  if (maxAlt - minAlt < 5) maxAlt = minAlt + 20;
  if (drivingSeconds <= 0 && points.length > 1) drivingSeconds = points.length;

  return {
    count: points.length,
    totalDistanceKm: dist,
    durationSeconds: Math.round(drivingSeconds),
    avgSpeedKmh: Number((drivingSeconds > 0 ? dist / (drivingSeconds / 3600) : 0).toFixed(1)),
    maxSpeedKmh: maxSpeed,
    minAlt,
    maxAlt,
    startTime: points[0].timestamp || null,
    endTime: points[points.length - 1].timestamp || null,
    bounds: [minLon, minLat, maxLon, maxLat]
  };
}

export function safeJsonForScript(obj) {
  return JSON.stringify(obj)
    .replace(/</g, '\\u003c')
    .replace(/>/g, '\\u003e')
    .replace(/&/g, '\\u0026')
    .replace(/\u2028/g, '\\u2028')
    .replace(/\u2029/g, '\\u2029');
}

export function generateGpxString(points, segments, titleText) {
  let xml = `<?xml version="1.0" encoding="UTF-8"?>\n<gpx version="1.1" creator="NNAPER" xmlns="http://www.topografix.com/GPX/1/1">\n  <metadata><name>Trasa ${escapeXml(titleText)}</name></metadata>\n  <trk>\n    <name>Trasa NNAPER - ${escapeXml(titleText)}</name>\n`;
  for (const seg of segments) {
    xml += '    <trkseg>\n';
    for (const p of seg) {
      xml += `      <trkpt lat="${p.lat}" lon="${p.lon}">\n`;
      if (p.altitude != null && !Number.isNaN(Number(p.altitude))) xml += `        <ele>${Number(p.altitude)}</ele>\n`;
      if (p.timestamp) xml += `        <time>${escapeXml(p.timestamp)}</time>\n`;
      if (p.speed_kmh != null && !Number.isNaN(Number(p.speed_kmh))) {
        xml += `        <speed>${(Number(p.speed_kmh) / 3.6).toFixed(2)}</speed>\n`;
      }
      xml += '      </trkpt>\n';
    }
    xml += '    </trkseg>\n';
  }
  xml += '  </trk>\n</gpx>';
  return xml;
}

export function generateCsvString(points) {
  const lines = ['\ufefftimestamp,latitude,longitude,altitude_m,speed_kmh,g_x,g_y,g_z'];
  for (const p of points) {
    lines.push([
      sanitizeCsvCell(p.timestamp ?? ''),
      sanitizeCsvCell(p.lat),
      sanitizeCsvCell(p.lon),
      sanitizeCsvCell(p.altitude != null ? p.altitude : ''),
      sanitizeCsvCell(p.speed_kmh != null ? p.speed_kmh : 0),
      sanitizeCsvCell(p.g_x != null ? p.g_x : ''),
      sanitizeCsvCell(p.g_y != null ? p.g_y : ''),
      sanitizeCsvCell(p.g_z != null ? p.g_z : '')
    ].join(','));
  }
  return `${lines.join('\n')}\n`;
}

export function generateGeoJsonString(points, segments, stats, titleText) {
  const multiCoords = segments.map((seg) => seg.map((p) => [p.lon, p.lat, p.altitude != null ? Number(p.altitude) : 0]));
  return JSON.stringify({
    type: 'FeatureCollection',
    features: [{
      type: 'Feature',
      geometry: { type: 'MultiLineString', coordinates: multiCoords },
      properties: {
        name: `Trasa ${titleText}`,
        distance_km: stats.totalDistanceKm,
        duration_seconds: stats.durationSeconds,
        points_count: points.length,
        segments_count: segments.length,
        avg_speed_kmh: stats.avgSpeedKmh,
        max_speed_kmh: stats.maxSpeedKmh
      }
    }]
  }, null, 2);
}

export function generateKmlString(points, segments, titleText, options = {}) {
  let kmlColor = 'ff00d406';
  if (options.colorMode === 'single' && options.singleColor) {
    const [r, g, b] = hexToRgb(options.singleColor);
    const h2 = (n) => n.toString(16).padStart(2, '0');
    kmlColor = `ff${h2(b)}${h2(g)}${h2(r)}`;
  }
  let placemarks = '';
  segments.forEach((seg, s) => {
    const coords = seg.map((p) => `${p.lon},${p.lat},${p.altitude != null ? p.altitude : 0}`).join(' ');
    placemarks += `    <Placemark><name>Segment ${s + 1}</name><styleUrl>#routeStyle</styleUrl><LineString><tessellate>1</tessellate><altitudeMode>clampToGround</altitudeMode><coordinates>${coords}</coordinates></LineString></Placemark>\n`;
  });
  return `<?xml version="1.0" encoding="UTF-8"?>\n<kml xmlns="http://www.opengis.net/kml/2.2">\n  <Document>\n    <name>Trasa NNAPER - ${escapeXml(titleText)}</name>\n    <Style id="routeStyle"><LineStyle><color>${kmlColor}</color><width>4</width></LineStyle></Style>\n${placemarks}  </Document>\n</kml>`;
}

export function generateSvgString(points, segments, stats, titleText, options = {}) {
  const W = 1200;
  const H = 800;
  const [minLon, minLat, maxLon, maxLat] = stats.bounds;
  const cosLat = Math.max(0.1, Math.cos((((minLat + maxLat) / 2) * Math.PI) / 180));
  const mapX = 60;
  const mapY = 105;
  const mapW = W - 120;
  const mapH = 665;
  const spanLon = Math.max(0.0001, (maxLon - minLon) * cosLat);
  const spanLat = Math.max(0.0001, maxLat - minLat);
  const scale = Math.min((mapW - 60) / spanLon, (mapH - 60) / spanLat);
  const offsetX = mapX + (mapW - spanLon * scale) / 2;
  const offsetY = mapY + (mapH - spanLat * scale) / 2;

  const toSvg = (lon, lat) => [
    (offsetX + (lon - minLon) * cosLat * scale).toFixed(2),
    (offsetY + (maxLat - lat) * scale).toFixed(2)
  ];

  const lines = [];
  for (const seg of segments) {
    for (let i = 1; i < seg.length; i++) {
      const [x0, y0] = toSvg(seg[i - 1].lon, seg[i - 1].lat);
      const [x1, y1] = toSvg(seg[i].lon, seg[i].lat);
      lines.push({
        x0, y0, x1, y1,
        col: getTrackHex(seg[i], options, stats),
        sortVal: (seg[i].color_speed !== undefined ? seg[i].color_speed : seg[i].speed_kmh) || 0
      });
    }
  }
  lines.sort((a, b) => a.sortVal - b.sortVal);
  const trackPaths = lines.map((l) => `<line x1="${l.x0}" y1="${l.y0}" x2="${l.x1}" y2="${l.y1}" stroke="${l.col}" stroke-width="3" stroke-linecap="round"/>`).join('\n');

  const safeTitle = escapeXml(String(titleText || 'Trasa').toUpperCase());
  return `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}" style="background:#090d16; font-family:system-ui, -apple-system, sans-serif;">
  <rect x="0" y="0" width="${W}" height="${H}" fill="#090d16"/>
  <rect x="${mapX}" y="${mapY}" width="${mapW}" height="${mapH}" fill="#0f172a" stroke="#1e293b" rx="8"/>
  <g>${trackPaths}</g>
  <rect x="60" y="25" width="840" height="70" rx="8" fill="#0f172a" stroke="#38bdf8" stroke-width="1.5"/>
  <text x="80" y="52" fill="#38bdf8" font-size="15" font-weight="bold">NNAPER • ${safeTitle}</text>
  <text x="80" y="75" fill="#cbd5e1" font-size="11.5" font-family="ui-monospace, monospace">Dystans: ${stats.totalDistanceKm.toFixed(2)} km  |  Czas: ${formatDuration(stats.durationSeconds)}  |  Śr. V: ${stats.avgSpeedKmh.toFixed(1)} km/h  |  V max: ${stats.maxSpeedKmh.toFixed(1)} km/h</text>
</svg>`;
}

export function generatePngBlob(points, segments, stats, titleText, options = {}) {
  const W = 1920;
  const H = 1080;
  const canvas = document.createElement('canvas');
  canvas.width = W;
  canvas.height = H;
  const ctx = canvas.getContext('2d');

  ctx.fillStyle = '#090d16';
  ctx.fillRect(0, 0, W, H);
  ctx.strokeStyle = '#1e293b';
  ctx.lineWidth = 1;
  for (let x = 60; x < W - 60; x += 80) { ctx.beginPath(); ctx.moveTo(x, 60); ctx.lineTo(x, H - 60); ctx.stroke(); }
  for (let y = 60; y < H - 60; y += 80) { ctx.beginPath(); ctx.moveTo(60, y); ctx.lineTo(W - 60, y); ctx.stroke(); }

  const [minLon, minLat, maxLon, maxLat] = stats.bounds;
  const cosLat = Math.max(0.1, Math.cos((((minLat + maxLat) / 2) * Math.PI) / 180));
  const mapX = 80;
  const mapY = 120;
  const mapW = W - 160;
  const mapH = H - 180;
  const spanLon = Math.max(0.0001, (maxLon - minLon) * cosLat);
  const spanLat = Math.max(0.0001, maxLat - minLat);
  const scale = Math.min((mapW - 100) / spanLon, (mapH - 100) / spanLat);
  const offsetX = mapX + (mapW - spanLon * scale) / 2;
  const offsetY = mapY + (mapH - spanLat * scale) / 2;
  const toScreen = (lon, lat) => [offsetX + (lon - minLon) * cosLat * scale, offsetY + (maxLat - lat) * scale];

  ctx.lineCap = 'round';
  ctx.lineJoin = 'round';
  const [gr, gg, gb] = getTrackRgb(points[0], options, stats);
  ctx.strokeStyle = `rgba(${gr}, ${gg}, ${gb}, 0.25)`;
  ctx.lineWidth = 11;
  for (const seg of segments) {
    if (seg.length < 2) continue;
    ctx.beginPath();
    seg.forEach((pt, idx) => {
      const [sx, sy] = toScreen(pt.lon, pt.lat);
      if (idx === 0) ctx.moveTo(sx, sy);
      else ctx.lineTo(sx, sy);
    });
    ctx.stroke();
  }

  ctx.lineWidth = 4;
  const lines = [];
  for (const seg of segments) {
    for (let i = 1; i < seg.length; i++) {
      const [x0, y0] = toScreen(seg[i - 1].lon, seg[i - 1].lat);
      const [x1, y1] = toScreen(seg[i].lon, seg[i].lat);
      lines.push({ x0, y0, x1, y1, col: getTrackColor(seg[i], options, stats), sortVal: (seg[i].color_speed ?? seg[i].speed_kmh) || 0 });
    }
  }
  lines.sort((a, b) => a.sortVal - b.sortVal);
  for (const l of lines) {
    ctx.strokeStyle = l.col;
    ctx.beginPath();
    ctx.moveTo(l.x0, l.y0);
    ctx.lineTo(l.x1, l.y1);
    ctx.stroke();
  }

  ctx.fillStyle = 'rgba(15, 23, 42, 0.95)';
  ctx.strokeStyle = '#38bdf8';
  ctx.lineWidth = 1.5;
  ctx.beginPath();
  ctx.roundRect(80, 40, 560, 100, 10);
  ctx.fill();
  ctx.stroke();

  ctx.fillStyle = '#38bdf8';
  ctx.font = 'bold 18px system-ui, sans-serif';
  ctx.fillText(`NNAPER • ${String(titleText || '').toUpperCase()}`, 100, 70);
  ctx.fillStyle = '#cbd5e1';
  ctx.font = '13.5px system-ui, sans-serif';
  ctx.fillText(`Dystans: ${stats.totalDistanceKm.toFixed(2)} km   |   Czas jazdy: ${formatDuration(stats.durationSeconds)}`, 100, 96);
  ctx.fillText(`Śr. prędkość: ${stats.avgSpeedKmh.toFixed(1)} km/h   |   V max: ${stats.maxSpeedKmh.toFixed(1)} km/h`, 100, 120);

  return new Promise((resolve) => canvas.toBlob((blob) => resolve(blob), 'image/png'));
}

export function generateHtmlString(points, segments, stats, titleText, scopeName, options = {}) {
  const isSingleDay = scopeName === 'day' || scopeName === 'active';
  const colorMode = options.colorMode || 'speed';
  const singleColor = options.singleColor || '#06b6d4';

  const compactPoints = points.map((p) => {
    const item = {
      lat: p.lat,
      lon: p.lon,
      speed_kmh: Math.round((p.speed_kmh || 0) * 10) / 10,
      color_speed: Math.round(((p.color_speed !== undefined ? p.color_speed : p.speed_kmh) || 0) * 10) / 10,
      altitude: p.altitude != null && !Number.isNaN(Number(p.altitude)) ? Math.round(Number(p.altitude) * 10) / 10 : null,
      timestamp: p.timestamp || null
    };
    if (isSingleDay) {
      item.g_x = p.g_x != null && !Number.isNaN(Number(p.g_x)) ? Math.round(Number(p.g_x) * 1000) / 1000 : null;
      item.g_y = p.g_y != null && !Number.isNaN(Number(p.g_y)) ? Math.round(Number(p.g_y) * 1000) / 1000 : null;
      item.g_z = p.g_z != null && !Number.isNaN(Number(p.g_z)) ? Math.round(Number(p.g_z) * 1000) / 1000 : null;
    }
    return item;
  });

  const safeTitle = escapeHtml(titleText);
  const rawJson = safeJsonForScript(compactPoints);
  const segLensJson = safeJsonForScript(segments.map((s) => s.length));
  const statsJson = safeJsonForScript(stats);

  return `<!DOCTYPE html>
<html lang="pl">
<head>
  <meta charset="utf-8" />
  <title>Trasa NNAPER - ${safeTitle}</title>
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <link rel="stylesheet" href="https://unpkg.com/leaflet@1.9.4/dist/leaflet.css" />
  <script src="https://unpkg.com/leaflet@1.9.4/dist/leaflet.js"></script>
  <style>
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body { background: #090d16; color: #f8fafc; font-family: system-ui, -apple-system, sans-serif; height: 100vh; display: flex; flex-direction: column; overflow: hidden; }
    header { background: #0f172a; border-bottom: 1px solid #334155; padding: 10px 18px; display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; }
    h1 { font-size: 15px; color: #38bdf8; }
    .kpi-row { display: flex; gap: 14px; flex-wrap: wrap; font-size: 12px; }
    .kpi-val { font-weight: 700; font-family: ui-monospace, monospace; color: #f8fafc; }
    #map { flex: 1; width: 100%; }
    .ctrl-bar { position: fixed; bottom: 20px; left: 50%; transform: translateX(-50%); z-index: 1000; background: rgba(15,23,42,0.94); border: 1px solid #334155; border-radius: 30px; padding: 6px 16px; display: flex; align-items: center; gap: 10px; }
    .ctrl-btn { background: #1e293b; color: #f8fafc; border: 1px solid #475569; padding: 5px 14px; border-radius: 16px; cursor: pointer; font-weight: 600; }
    #timeline-slider { width: 220px; accent-color: #38bdf8; }
    #hud { position: fixed; top: 72px; right: 14px; z-index: 1000; background: rgba(15,23,42,0.94); border: 1px solid #38bdf8; border-radius: 8px; padding: 10px 14px; min-width: 190px; font-size: 12px; }
  </style>
</head>
<body>
  <header>
    <h1>Trasa NNAPER: ${safeTitle}</h1>
    <div class="kpi-row">
      <span>Dystans: <b class="kpi-val">${stats.totalDistanceKm.toFixed(2)} km</b></span>
      <span>Czas: <b class="kpi-val">${formatDuration(stats.durationSeconds)}</b></span>
      <span>Śr. V: <b class="kpi-val">${stats.avgSpeedKmh.toFixed(1)} km/h</b></span>
      <span>V max: <b class="kpi-val">${stats.maxSpeedKmh.toFixed(1)} km/h</b></span>
      <span>Punkty: <b class="kpi-val">${points.length}</b></span>
    </div>
  </header>
  <div id="map"></div>
  <div id="hud">
    <div>Czas: <b id="h-time">--:--:--</b></div>
    <div>Prędkość: <b id="h-spd">0.0 km/h</b></div>
    <div>Wysokość: <b id="h-alt">-- m</b></div>
  </div>
  <div class="ctrl-bar">
    <button id="btn-play" class="ctrl-btn" type="button">Odtwórz</button>
    <input type="range" id="timeline-slider" min="0" max="${Math.max(0, points.length - 1)}" value="0" />
    <span id="lbl-prog">1 / ${points.length}</span>
    <label><input type="checkbox" id="chk-follow" checked /> Kamera</label>
  </div>
  <script>
    const points = ${rawJson};
    const segLens = ${segLensJson};
    const stats = ${statsJson};
    const colorMode = ${safeJsonForScript(colorMode)};
    const singleColor = ${safeJsonForScript(singleColor)};
    const segments = [];
    for (let off = 0, i = 0; i < segLens.length; i++) { segments.push(points.slice(off, off + segLens[i])); off += segLens[i]; }
    if (points.length && typeof L !== 'undefined') {
      const map = L.map('map', { attributionControl: false, preferCanvas: true }).setView([points[0].lat, points[0].lon], 13);
      L.tileLayer('https://{s}.basemaps.cartocdn.com/rastertiles/dark_all/{z}/{x}/{y}{r}.png', { maxZoom: 19, subdomains: 'abcd' }).addTo(map);
      const group = L.featureGroup().addTo(map);
      segments.forEach((seg) => {
        if (seg.length >= 2) L.polyline(seg.map((p) => [p.lat, p.lon]), { color: colorMode === 'single' ? singleColor : '#38bdf8', weight: 3.5 }).addTo(group);
      });
      map.fitBounds(group.getBounds(), { padding: [30, 30] });
      const marker = L.circleMarker([points[0].lat, points[0].lon], { radius: 6, fillColor: '#38bdf8', color: '#fff', weight: 2, fillOpacity: 1 }).addTo(map);
      const timestamps = new Float64Array(points.length);
      for (let i = 0; i < points.length; i++) timestamps[i] = points[i].timestamp ? Date.parse(points[i].timestamp) : NaN;
      let idx = 0, playing = false, raf = null, lastNow = 0, vTime = timestamps[0] || 0;
      const slider = document.getElementById('timeline-slider');
      const btnPlay = document.getElementById('btn-play');
      const chkFollow = document.getElementById('chk-follow');
      function render(i) {
        idx = i;
        const p = points[i];
        marker.setLatLng([p.lat, p.lon]);
        if (chkFollow.checked) map.panTo([p.lat, p.lon], { animate: false });
        document.getElementById('h-time').textContent = p.timestamp ? p.timestamp.split('T').pop().replace('Z', '') : '--:--:--';
        document.getElementById('h-spd').textContent = (p.speed_kmh || 0).toFixed(1) + ' km/h';
        document.getElementById('h-alt').textContent = p.altitude != null ? p.altitude.toFixed(1) + ' m' : '-- m';
        slider.value = i;
        document.getElementById('lbl-prog').textContent = (i + 1) + ' / ' + points.length;
      }
      function loop(now) {
        if (!playing) return;
        const dt = Math.min(250, now - lastNow); lastNow = now;
        if (!Number.isNaN(timestamps[idx])) {
          vTime += dt * 30;
          let target = idx;
          while (target < points.length - 1 && !Number.isNaN(timestamps[target + 1]) && vTime >= timestamps[target + 1]) target++;
          if (target !== idx) render(target);
        } else if (idx < points.length - 1) {
          render(idx + 1);
        }
        if (idx >= points.length - 1) { playing = false; btnPlay.textContent = 'Odtwórz'; return; }
        raf = requestAnimationFrame(loop);
      }
      btnPlay.onclick = () => {
        if (playing) { playing = false; cancelAnimationFrame(raf); btnPlay.textContent = 'Odtwórz'; }
        else { if (idx >= points.length - 1) { render(0); vTime = timestamps[0] || 0; } playing = true; lastNow = performance.now(); btnPlay.textContent = 'Pauza'; raf = requestAnimationFrame(loop); }
      };
      slider.oninput = (e) => {
        const i = parseInt(e.target.value, 10) || 0;
        if (!Number.isNaN(timestamps[i])) vTime = timestamps[i];
        render(i);
      };
      render(0);
    }
  </script>
</body>
</html>`;
}
