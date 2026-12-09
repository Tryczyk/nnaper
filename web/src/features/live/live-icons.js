/**
 * Crisp vector SVG icons for Live Telemetry layers:
 * - Aircraft (ADS-B, rotated by heading)
 * - Ship (AIS, rotated by heading)
 * - Live Road Camera
 * - Road Incident / Warning
 */

const SVG_LIVE_AIRCRAFT = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64">
  <path d="M32 6 L37 24 L56 33 L56 39 L37 35 L36 49 L44 54 L44 58 L32 55 L20 58 L20 54 L28 49 L27 35 L8 39 L8 33 L27 24 Z"
    fill="#38bdf8" stroke="#090d16" stroke-width="2.6" stroke-linejoin="round"/>
</svg>`;

const SVG_LIVE_SHIP = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64">
  <path d="M32 7 L46 24 L42 54 L32 58 L22 54 L18 24 Z"
    fill="#22c55e" stroke="#090d16" stroke-width="3" stroke-linejoin="round"/>
  <circle cx="32" cy="27" r="4.5" fill="#090d16"/>
</svg>`;

const SVG_LIVE_CAMERA = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64">
  <rect x="4" y="4" width="56" height="56" rx="14" fill="#0f172a" stroke="#38bdf8" stroke-width="3.5"/>
  <rect x="13" y="21" width="26" height="22" rx="5" fill="#38bdf8"/>
  <polygon points="40,27 52,20 52,44 40,37" fill="#7dd3fc"/>
  <circle cx="21" cy="28" r="2.6" fill="#ef4444"/>
</svg>`;

const SVG_LIVE_INCIDENT = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64">
  <path d="M32 7 L58 53 C59 55 57.6 57.5 55.3 57.5 L8.7 57.5 C6.4 57.5 5 55 6 53 Z"
    fill="#f59e0b" stroke="#090d16" stroke-width="3.5" stroke-linejoin="round"/>
  <rect x="29.2" y="23" width="5.6" height="17" rx="2.8" fill="#090d16"/>
  <circle cx="32" cy="47.5" r="3.4" fill="#090d16"/>
</svg>`;

const LIVE_ICON_DEFS = {
  'icon-live-aircraft': { svg: SVG_LIVE_AIRCRAFT, w: 28, h: 28 },
  'icon-live-ship': { svg: SVG_LIVE_SHIP, w: 24, h: 24 },
  'icon-live-camera': { svg: SVG_LIVE_CAMERA, w: 26, h: 26 },
  'icon-live-incident': { svg: SVG_LIVE_INCIDENT, w: 26, h: 26 }
};

function registerOneIcon(map, iconId, def) {
  if (!map || (map.hasImage && map.hasImage(iconId))) return;
  const ratio = Math.max(3, Math.ceil((window.devicePixelRatio || 1) * 2));
  const img = new Image();
  img.crossOrigin = 'anonymous';
  img.onload = () => {
    try {
      if (map.hasImage && map.hasImage(iconId)) return;
      const pad = Math.round(2 * ratio);
      const cw = Math.round(def.w * ratio) + pad * 2;
      const ch = Math.round(def.h * ratio) + pad * 2;
      const canvas = document.createElement('canvas');
      canvas.width = cw;
      canvas.height = ch;
      const ctx = canvas.getContext('2d');
      ctx.clearRect(0, 0, cw, ch);
      ctx.shadowColor = 'rgba(0, 0, 0, 0.55)';
      ctx.shadowBlur = 1.5 * ratio;
      ctx.drawImage(img, pad, pad, def.w * ratio, def.h * ratio);
      map.addImage(iconId, ctx.getImageData(0, 0, cw, ch), { pixelRatio: ratio });
      if (typeof map.triggerRepaint === 'function') map.triggerRepaint();
    } catch {
      // ignore if style is changing
    }
  };
  img.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(def.svg)}`;
}

export function registerLiveMapIcons(map) {
  if (!map || map._liveIconsRegistered) return;
  map._liveIconsRegistered = true;

  Object.entries(LIVE_ICON_DEFS).forEach(([id, def]) => registerOneIcon(map, id, def));
  map.on('styleimagemissing', (e) => {
    if (e && LIVE_ICON_DEFS[e.id]) {
      registerOneIcon(map, e.id, LIVE_ICON_DEFS[e.id]);
    }
  });
}
