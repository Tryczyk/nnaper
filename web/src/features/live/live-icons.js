/**
 * Crisp inline SVG map icons for NNAPER Centrum Live layers
 * (ADS-B aircraft, AIS ships, airports, seaports, PKP trains, GPS/GTFS transit,
 * stops/stations, cameras, incidents, IMGW weather, GIOŚ air quality).
 */

const LIVE_SVG_ICONS = {
  'icon-live-aircraft': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <path d="M24 4 L27.5 17 L42 23 L42 27 L27.5 24 L27 36 L33 40 L33 43 L24 40.5 L15 43 L15 40 L21 36 L20.5 24 L6 27 L6 23 L20.5 17 Z"
          fill="#38bdf8" stroke="#090d16" stroke-width="2.2" stroke-linejoin="round"/>
  </svg>`,
  'icon-live-ship': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <path d="M24 5 L34 22 L31 42 L17 42 L14 22 Z" fill="#10b981" stroke="#090d16" stroke-width="2.4" stroke-linejoin="round"/>
    <circle cx="24" cy="24" r="3.5" fill="#ecfdf5"/>
  </svg>`,
  'icon-live-airport-large': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <circle cx="24" cy="24" r="20" fill="#0284c7" stroke="#ffffff" stroke-width="2.8"/>
    <path d="M24 11 L26.5 20 L36 24 L36 27 L26.5 25 L26 33 L30 35.5 L30 37.5 L24 36 L18 37.5 L18 35.5 L22 33 L21.5 25 L12 27 L12 24 L21.5 20 Z" fill="#ffffff"/>
  </svg>`,
  'icon-live-airport-small': `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40" viewBox="0 0 48 48">
    <circle cx="24" cy="24" r="17" fill="#0f172a" stroke="#38bdf8" stroke-width="3"/>
    <path d="M24 13 L26 21 L34 24.5 L34 27 L26 25.5 L25.5 32 L29 34 L29 36 L24 34.5 L19 36 L19 34 L22.5 32 L22 25.5 L14 27 L14 24.5 L22 21 Z" fill="#7dd3fc"/>
  </svg>`,
  'icon-live-port': `<svg xmlns="http://www.w3.org/2000/svg" width="44" height="44" viewBox="0 0 48 48">
    <circle cx="24" cy="24" r="19" fill="#065f46" stroke="#a7f3d0" stroke-width="2.8"/>
    <circle cx="24" cy="14.5" r="3.2" fill="none" stroke="#ffffff" stroke-width="2.6"/>
    <path d="M24 18 L24 35 M17 22 L31 22 M14 27 C14 33 18.5 36.5 24 36.5 C29.5 36.5 34 33 34 27" fill="none" stroke="#ffffff" stroke-width="2.8" stroke-linecap="round"/>
  </svg>`,
  'icon-live-camera': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <circle cx="24" cy="24" r="20" fill="#0f172a" stroke="#f59e0b" stroke-width="3"/>
    <rect x="12" y="17" width="18" height="14" rx="3" fill="#f59e0b"/>
    <polygon points="31,21 38,17 38,31 31,27" fill="#fde68a"/>
    <circle cx="19" cy="24" r="3" fill="#0f172a"/>
  </svg>`,
  'icon-live-incident': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <polygon points="24,6 44,41 4,41" fill="#ef4444" stroke="#ffffff" stroke-width="3" stroke-linejoin="round"/>
    <rect x="22" y="18" width="4" height="11" rx="1.5" fill="#ffffff"/>
    <circle cx="24" cy="34" r="2.4" fill="#ffffff"/>
  </svg>`,
  'icon-live-transit-gps': `<svg xmlns="http://www.w3.org/2000/svg" width="44" height="44" viewBox="0 0 48 48">
    <circle cx="24" cy="24" r="19" fill="#059669" stroke="#ffffff" stroke-width="2.8"/>
    <path d="M24 10 L32 32 L24 27 L16 32 Z" fill="#ffffff"/>
  </svg>`,
  'icon-live-transit-sched': `<svg xmlns="http://www.w3.org/2000/svg" width="44" height="44" viewBox="0 0 48 48">
    <circle cx="24" cy="24" r="18.5" fill="#d97706" fill-opacity="0.84" stroke="#fef3c7" stroke-width="2.6" stroke-dasharray="6 4"/>
    <path d="M24 11 L31 32 L24 27.5 L17 32 Z" fill="#fffbeb"/>
  </svg>`,
  'icon-live-train': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <rect x="9" y="7" width="30" height="34" rx="8" fill="#0284c7" stroke="#ffffff" stroke-width="2.8"/>
    <rect x="14" y="13" width="20" height="11" rx="3" fill="#e0f2fe"/>
    <circle cx="17.5" cy="31" r="2.5" fill="#fde047"/>
    <circle cx="30.5" cy="31" r="2.5" fill="#fde047"/>
  </svg>`,
  'icon-live-stop-rail': `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40" viewBox="0 0 48 48">
    <rect x="7" y="7" width="34" height="34" rx="7" fill="#1e3a8a" stroke="#93c5fd" stroke-width="3"/>
    <text x="24" y="31" text-anchor="middle" font-family="sans-serif" font-weight="800" font-size="18" fill="#ffffff">PKP</text>
  </svg>`,
  'icon-live-satellite': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <g transform="rotate(-35 24 24)" stroke="#090d16" stroke-width="2.2" stroke-linejoin="round">
      <rect x="3" y="17" width="14" height="14" rx="1.5" fill="#a855f7"/>
      <rect x="31" y="17" width="14" height="14" rx="1.5" fill="#a855f7"/>
      <rect x="18" y="13" width="12" height="22" rx="3.5" fill="#f3e8ff"/>
    </g>
  </svg>`,
  'icon-live-weather': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <circle cx="24" cy="24" r="19" fill="#0f172a" stroke="#38bdf8" stroke-width="3"/>
    <circle cx="24" cy="24" r="10" fill="#38bdf8" opacity="0.28"/>
    <circle cx="24" cy="24" r="5" fill="#7dd3fc"/>
  </svg>`,
  'icon-live-weather-warn': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 48 48">
    <circle cx="24" cy="24" r="20" fill="#7c2d12" stroke="#f97316" stroke-width="3.5"/>
    <polygon points="24,11 35,33 13,33" fill="#f97316" stroke="#ffffff" stroke-width="1.8" stroke-linejoin="round"/>
    <rect x="22.5" y="18" width="3" height="7.5" rx="1" fill="#ffffff"/>
    <circle cx="24" cy="29" r="1.8" fill="#ffffff"/>
  </svg>`
};

export function ensureLiveIcons(map) {
  if (!map || !map.style) return;
  if (!map._liveIconsLoading) map._liveIconsLoading = new Set();
  if (!map._liveIconsMissingHooked) {
    map._liveIconsMissingHooked = true;
    map.on('styleimagemissing', (e) => {
      if (e && LIVE_SVG_ICONS[e.id]) ensureLiveIcons(map);
    });
  }

  Object.entries(LIVE_SVG_ICONS).forEach(([id, svg]) => {
    if (map.hasImage && map.hasImage(id)) return;
    if (map._liveIconsLoading.has(id)) return;
    map._liveIconsLoading.add(id);

    const img = new Image();
    img.onload = () => {
      map._liveIconsLoading.delete(id);
      if (!map.style || (map.hasImage && map.hasImage(id))) return;
      const size = 48;
      const canvas = document.createElement('canvas');
      canvas.width = size;
      canvas.height = size;
      const ctx = canvas.getContext('2d');
      ctx.drawImage(img, 0, 0, size, size);
      try {
        map.addImage(id, ctx.getImageData(0, 0, size, size), { pixelRatio: 2 });
        map.triggerRepaint?.();
      } catch {
        // ignore style race
      }
    };
    img.onerror = () => {
      map._liveIconsLoading.delete(id);
    };
    img.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
  });
}
