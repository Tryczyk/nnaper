import maplibregl from 'maplibre-gl';
import { apiJson } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { formatCoord } from '../../core/geo.js';
import { getActiveProfileId, isAuthenticated } from './session.js';

export function createAuthStatsController(map) {
  let statsBoxEl = null;
  let lastStatsData = null;
  let statsAbortCtrl = null;
  let statsDebounceTimer = null;
  let statsRequestSeq = 0;
  let extremeMarkers = [];

  function clearExtremeMarkers() {
    extremeMarkers.forEach((m) => {
      try { m.remove(); } catch {}
    });
    extremeMarkers = [];
  }

  function renderExtremePointsOnMap(st) {
    clearExtremeMarkers();
    if (!map || !st || !statsBoxEl) return;
    const chk = statsBoxEl.querySelector('#chk-show-extreme-points');
    if (chk && !chk.checked) return;

    const defs = [
      { key: 'north_point', dir: 'north', code: 'N', title: 'Najbardziej na Północ (N)', color: '#38bdf8' },
      { key: 'south_point', dir: 'south', code: 'S', title: 'Najbardziej na Południe (S)', color: '#f43f5e' },
      { key: 'east_point', dir: 'east', code: 'E', title: 'Najbardziej na Wschód (E)', color: '#10b981' },
      { key: 'west_point', dir: 'west', code: 'W', title: 'Najbardziej na Zachód (W)', color: '#f59e0b' }
    ];

    defs.forEach((d) => {
      const pt = st[d.key];
      if (!pt || typeof pt.lat !== 'number' || typeof pt.lon !== 'number') return;
      const el = document.createElement('div');
      el.className = `extreme-point-marker extreme-point-${d.dir}`;
      el.title = `${d.title}: ${formatCoord(pt.lat, true, 5)}, ${formatCoord(pt.lon, false, 5)}`;

      const pill = document.createElement('div');
      pill.className = 'extreme-point-pill';
      pill.style.borderColor = d.color;
      pill.style.color = d.color;
      pill.textContent = d.code;

      const dot = document.createElement('div');
      dot.className = 'extreme-point-dot';
      dot.style.backgroundColor = d.color;
      dot.style.boxShadow = `0 0 10px ${d.color}`;

      el.append(pill, dot);
      el.addEventListener('click', (ev) => {
        ev.stopPropagation();
        map.flyTo({ center: [pt.lon, pt.lat], zoom: Math.max(map.getZoom(), 14), duration: 750 });
      });

      extremeMarkers.push(new maplibregl.Marker({ element: el, anchor: 'bottom' }).setLngLat([pt.lon, pt.lat]).addTo(map));
    });
  }

  async function loadStats(force = false) {
    if (!statsBoxEl || !statsBoxEl.isConnected || !isAuthenticated()) {
      clearExtremeMarkers();
      return;
    }
    const reqSeq = ++statsRequestSeq;
    if (statsAbortCtrl) {
      try { statsAbortCtrl.abort(); } catch {}
    }
    statsAbortCtrl = new AbortController();
    try {
      const profId = getActiveProfileId();
      const params = new URLSearchParams();
      if (profId) params.set('profile_id', profId);
      if (force) params.set('force', 'true');
      const qs = params.toString();
      const st = await apiJson(`/api/stats${qs ? `?${qs}` : ''}`, {
        method: 'GET',
        signal: statsAbortCtrl.signal,
        cache: 'no-store'
      });
      if (reqSeq !== statsRequestSeq || !statsBoxEl.isConnected) return;
      lastStatsData = st;

      const elAvgSpd = statsBoxEl.querySelector('#stat-avg-speed');
      const elMaxSpd = statsBoxEl.querySelector('#stat-max-speed');
      const elTotKm = statsBoxEl.querySelector('#stat-total-km');
      const elUniqKm = statsBoxEl.querySelector('#stat-unique-km');
      if (elAvgSpd) elAvgSpd.textContent = `${Number(st.avg_speed_kmh || 0).toFixed(1)} km/h`;
      if (elMaxSpd) elMaxSpd.textContent = `${Number(st.max_speed_kmh || 0).toFixed(1)} km/h`;
      if (elTotKm) elTotKm.textContent = `${Number(st.total_km || 0).toFixed(2)} km`;
      if (elUniqKm) elUniqKm.textContent = `${Number(st.unique_km || 0).toFixed(2)} km`;

      const dirMap = {
        north: { pt: st.north_point, label: 'N', val: st.north_point ? formatCoord(st.north_point.lat, true, 4) : '--' },
        south: { pt: st.south_point, label: 'S', val: st.south_point ? formatCoord(st.south_point.lat, true, 4) : '--' },
        east: { pt: st.east_point, label: 'E', val: st.east_point ? formatCoord(st.east_point.lon, false, 4) : '--' },
        west: { pt: st.west_point, label: 'W', val: st.west_point ? formatCoord(st.west_point.lon, false, 4) : '--' }
      };

      statsBoxEl.querySelectorAll('.extreme-pt-btn').forEach((btn) => {
        const info = dirMap[btn.getAttribute('data-dir')];
        if (!info) return;
        btn.textContent = `${info.label}: ${info.val}`;
        btn.onclick = () => {
          if (map && info.pt && typeof info.pt.lat === 'number' && typeof info.pt.lon === 'number') {
            map.flyTo({ center: [info.pt.lon, info.pt.lat], zoom: 14, duration: 750 });
          }
        };
      });

      renderExtremePointsOnMap(st);
    } catch (err) {
      if (err.name !== 'AbortError' && err.code !== 'UNAUTHENTICATED') {
        console.warn('Nie udało się pobrać statystyk konta:', err);
      }
    }
  }

  function scheduleStatsLoad(force = false) {
    if (statsDebounceTimer) clearTimeout(statsDebounceTimer);
    statsDebounceTimer = setTimeout(() => loadStats(force), 80);
  }

  function createStatsBoxEl() {
    statsBoxEl = document.createElement('div');
    statsBoxEl.id = 'account-stats-box';
    statsBoxEl.className = 'auth-account-stats-box';
    statsBoxEl.innerHTML = `
      <div class="auth-stats-header">
        <span class="auth-stats-title">Statystyki konta</span>
      </div>
      <div id="account-stats-content" class="auth-stats-content">
        <div class="auth-stat-row"><span>Średnia prędkość:</span><strong id="stat-avg-speed" class="auth-stat-accent">-- km/h</strong></div>
        <div class="auth-stat-row"><span>Max prędkość:</span><strong id="stat-max-speed">-- km/h</strong></div>
        <div class="auth-stat-row"><span>Przejechane km:</span><strong id="stat-total-km">-- km</strong></div>
        <div class="auth-stat-row"><span>Unikalne km:</span><strong id="stat-unique-km" class="auth-stat-success">-- km</strong></div>
        <div class="auth-extreme-section">
          <label class="auth-extreme-toggle">
            <span>Skrajne punkty na mapie (N/S/E/W):</span>
            <input type="checkbox" id="chk-show-extreme-points" checked />
          </label>
          <div id="extreme-points-grid" class="extreme-points-grid">
            <button type="button" data-dir="north" class="extreme-pt-btn extreme-pt-north">N: --</button>
            <button type="button" data-dir="south" class="extreme-pt-btn extreme-pt-south">S: --</button>
            <button type="button" data-dir="east" class="extreme-pt-btn extreme-pt-east">E: --</button>
            <button type="button" data-dir="west" class="extreme-pt-btn extreme-pt-west">W: --</button>
          </div>
        </div>
        <button type="button" id="btn-open-discovery-stats" class="discovery-account-open-btn" title="Otwórz statystyki odkrycia (Ziemia - Ulica)">Statystyki odkrycia</button>
        <button type="button" id="btn-open-trips-journal" class="discovery-account-open-btn trips-account-open-btn" title="Otwórz listę automatycznie wykrytych przejazdów GPS">Dziennik podróży</button>
        <button type="button" id="btn-open-summary" class="discovery-account-open-btn trips-account-open-btn" title="Kilometry, nowe drogi i najdłuższy przejazd w miesiącu lub roku">Podsumowanie miesiąca i roku</button>
        <button type="button" id="btn-open-badges" class="discovery-account-open-btn trips-account-open-btn" title="Zdobyte progi i dni z rzędu">Odznaki i serie</button>
        <button type="button" id="btn-open-refuels" class="discovery-account-open-btn trips-account-open-btn" title="Litry, koszty i rzeczywiste spalanie">Dziennik tankowań</button>
      </div>
    `;
    statsBoxEl.querySelector('#chk-show-extreme-points')?.addEventListener('change', () => renderExtremePointsOnMap(lastStatsData));
    statsBoxEl.querySelector('#btn-open-discovery-stats')?.addEventListener('click', () => events.emit(EVENTS.DISCOVERY_OPEN));
    statsBoxEl.querySelector('#btn-open-trips-journal')?.addEventListener('click', () => events.emit(EVENTS.TRIPS_OPEN));
    statsBoxEl.querySelector('#btn-open-summary')?.addEventListener('click', () => events.emit(EVENTS.SUMMARY_OPEN));
    statsBoxEl.querySelector('#btn-open-badges')?.addEventListener('click', () => events.emit(EVENTS.BADGES_OPEN));
    statsBoxEl.querySelector('#btn-open-refuels')?.addEventListener('click', () => events.emit(EVENTS.REFUELS_OPEN));
    return statsBoxEl;
  }

  function resetStatsView() {
    clearExtremeMarkers();
    statsBoxEl = null;
  }

  function abortPendingStats() {
    if (statsDebounceTimer) {
      clearTimeout(statsDebounceTimer);
      statsDebounceTimer = null;
    }
    if (statsAbortCtrl) {
      try { statsAbortCtrl.abort(); } catch {}
      statsAbortCtrl = null;
    }
  }

  return { createStatsBoxEl, scheduleStatsLoad, loadStats, resetStatsView, abortPendingStats };
}
