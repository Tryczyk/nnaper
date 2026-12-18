import maplibregl from 'maplibre-gl';
import { getManeuverIconSvg, getVoiceIconSvg } from './nav-icons.js';
import { formatEtaClock, formatNavDistance, formatNavDuration } from './nav-math.js';

export function createNavHud(map, { onToggleVoice, onToggleViewMode, onCycleSimSpeed, onRecenter, onFallbackSim, onStop } = {}) {
  const hudEl = document.getElementById('nav-hud');
  const iconEl = document.getElementById('nav-maneuver-icon');
  const distEl = document.getElementById('nav-maneuver-dist');
  const textEl = document.getElementById('nav-maneuver-text');
  const nextStripEl = document.getElementById('nav-next-strip');
  const nextIconEl = document.getElementById('nav-next-icon');
  const nextTextEl = document.getElementById('nav-next-text');
  const cameraAlertEl = document.getElementById('nav-camera-alert');
  const statusBannerEl = document.getElementById('nav-status-banner');
  const statusTextEl = document.getElementById('nav-status-text');
  const fallbackSimBtn = document.getElementById('nav-btn-fallback-sim');
  const etaEl = document.getElementById('nav-eta-val');
  const remTimeEl = document.getElementById('nav-rem-time');
  const remDistEl = document.getElementById('nav-rem-dist');
  const speedValEl = document.getElementById('nav-speed-val');
  const speedLimitEl = document.getElementById('nav-speed-limit');
  const modeBadgeEl = document.getElementById('nav-mode-badge');
  const voiceBtn = document.getElementById('nav-btn-voice');
  const viewModeBtn = document.getElementById('nav-btn-view-mode');
  const simSpeedBtn = document.getElementById('nav-btn-sim-speed');
  const recenterBtn = document.getElementById('nav-btn-recenter');
  const stopBtn = document.getElementById('nav-btn-stop');

  let puckMarker = null;

  voiceBtn?.addEventListener('click', () => onToggleVoice?.());
  viewModeBtn?.addEventListener('click', () => onToggleViewMode?.());
  simSpeedBtn?.addEventListener('click', () => onCycleSimSpeed?.());
  recenterBtn?.addEventListener('click', () => onRecenter?.());
  fallbackSimBtn?.addEventListener('click', () => onFallbackSim?.());
  stopBtn?.addEventListener('click', () => onStop?.());

  function ensureRouteLayers() {
    if (!map) return;
    if (!map.getSource('nav-route-progress-src')) {
      map.addSource('nav-route-progress-src', {
        type: 'geojson',
        data: { type: 'FeatureCollection', features: [] }
      });
    }
    if (!map.getLayer('nav-route-passed-line')) {
      map.addLayer({
        id: 'nav-route-passed-line',
        type: 'line',
        source: 'nav-route-progress-src',
        filter: ['==', ['get', 'kind'], 'passed'],
        layout: { 'line-cap': 'round', 'line-join': 'round' },
        paint: { 'line-color': '#475569', 'line-width': 6, 'line-opacity': 0.85 }
      });
    }
    if (!map.getLayer('nav-route-remaining-casing')) {
      map.addLayer({
        id: 'nav-route-remaining-casing',
        type: 'line',
        source: 'nav-route-progress-src',
        filter: ['==', ['get', 'kind'], 'remaining'],
        layout: { 'line-cap': 'round', 'line-join': 'round' },
        paint: { 'line-color': '#020617', 'line-width': 11, 'line-opacity': 0.9 }
      });
    }
    if (!map.getLayer('nav-route-remaining-line')) {
      map.addLayer({
        id: 'nav-route-remaining-line',
        type: 'line',
        source: 'nav-route-progress-src',
        filter: ['==', ['get', 'kind'], 'remaining'],
        layout: { 'line-cap': 'round', 'line-join': 'round' },
        paint: { 'line-color': '#38bdf8', 'line-width': 6.5, 'line-opacity': 1 }
      });
    }
  }

  function removeRouteLayers() {
    if (!map) return;
    ['nav-route-remaining-line', 'nav-route-remaining-casing', 'nav-route-passed-line'].forEach((id) => {
      if (map.getLayer(id)) map.removeLayer(id);
    });
    if (map.getSource('nav-route-progress-src')) map.removeSource('nav-route-progress-src');
  }

  function updateRouteProgress(coords, st) {
    const src = map?.getSource('nav-route-progress-src');
    if (!src || !coords?.length || !st) return;
    const snapPt = [st.snappedLon, st.snappedLat];
    const passedCoords = coords.slice(0, st.segmentIndex + 1).concat([snapPt]);
    const remainingCoords = [snapPt].concat(coords.slice(st.segmentIndex + 1));

    const features = [];
    if (passedCoords.length >= 2) {
      features.push({ type: 'Feature', properties: { kind: 'passed' }, geometry: { type: 'LineString', coordinates: passedCoords } });
    }
    if (remainingCoords.length >= 2) {
      features.push({ type: 'Feature', properties: { kind: 'remaining' }, geometry: { type: 'LineString', coordinates: remainingCoords } });
    }
    src.setData({ type: 'FeatureCollection', features });
  }

  function updatePuck(st) {
    if (!map || !st) return;
    if (!puckMarker) {
      const el = document.createElement('div');
      el.className = 'nav-puck-marker';
      el.innerHTML = '<svg width="34" height="34" viewBox="0 0 36 36" aria-hidden="true"><circle cx="18" cy="18" r="15" fill="rgba(14,165,233,0.22)"/><polygon points="18,4 28,28 18,22 8,28" fill="#38bdf8" stroke="#ffffff" stroke-width="2" stroke-linejoin="round"/></svg>';
      puckMarker = new maplibregl.Marker({
        element: el,
        rotationAlignment: 'map',
        pitchAlignment: 'map'
      })
        .setLngLat([st.snappedLon, st.snappedLat])
        .setRotation(st.displayHeading)
        .addTo(map);
    } else {
      puckMarker.setLngLat([st.snappedLon, st.snappedLat]);
      puckMarker.setRotation(st.displayHeading);
    }
  }

  function removePuck() {
    if (puckMarker) {
      try { puckMarker.remove(); } catch {}
      puckMarker = null;
    }
  }

  function renderState(st) {
    if (!hudEl || !st) return;
    if (iconEl) iconEl.innerHTML = getManeuverIconSvg(st.arrived ? 'arrive' : st.nextStep.maneuver);
    if (distEl) distEl.textContent = st.arrived ? 'Cel osiągnięty' : formatNavDistance(st.distToManeuverM);
    if (textEl) textEl.textContent = st.arrived ? 'Dojechałeś do celu' : st.nextStep.instruction;

    if (nextStripEl && nextIconEl && nextTextEl) {
      if (!st.arrived && st.upcomingStep?.instruction) {
        nextIconEl.innerHTML = getManeuverIconSvg(st.upcomingStep.maneuver);
        nextTextEl.textContent = `Następnie: ${st.upcomingStep.instruction}`;
        nextStripEl.hidden = false;
      } else {
        nextStripEl.hidden = true;
      }
    }

    if (cameraAlertEl) {
      if (st.upcomingCamera && !st.arrived) {
        const lim = st.upcomingCamera.maxspeed ? ` · ${st.upcomingCamera.maxspeed} km/h` : '';
        cameraAlertEl.textContent = `${st.upcomingCamera.label} za ${formatNavDistance(st.upcomingCamera.distanceM)}${lim}`;
        cameraAlertEl.hidden = false;
      } else {
        cameraAlertEl.hidden = true;
      }
    }

    if (etaEl) etaEl.textContent = formatEtaClock(st.etaTimestampMs);
    if (remTimeEl) remTimeEl.textContent = formatNavDuration(st.remainingS);
    if (remDistEl) remDistEl.textContent = formatNavDistance(st.remainingM);
    if (speedValEl) speedValEl.textContent = String(st.speedKmh);

    if (speedLimitEl) {
      if (st.speedLimitKmh > 0) {
        speedLimitEl.textContent = String(Math.round(st.speedLimitKmh));
        speedLimitEl.classList.toggle('is-exceeded', st.speedKmh > st.speedLimitKmh + 5);
        speedLimitEl.hidden = false;
      } else {
        speedLimitEl.hidden = true;
      }
    }
  }

  return {
    open(simulateMode) {
      document.body.classList.add('navigation-active');
      if (hudEl) hudEl.setAttribute('aria-hidden', 'false');
      if (modeBadgeEl) modeBadgeEl.textContent = simulateMode ? 'SYMULACJA' : 'GPS';
      if (simSpeedBtn) {
        simSpeedBtn.hidden = !simulateMode;
        simSpeedBtn.textContent = '1x';
      }
      if (statusBannerEl) statusBannerEl.hidden = true;
      ensureRouteLayers();
    },
    close() {
      document.body.classList.remove('navigation-active');
      if (hudEl) hudEl.setAttribute('aria-hidden', 'true');
      removePuck();
      removeRouteLayers();
    },
    setStatusBanner(text, showFallbackSim = false) {
      if (!statusBannerEl || !statusTextEl) return;
      if (!text) {
        statusBannerEl.hidden = true;
        return;
      }
      statusTextEl.textContent = text;
      if (fallbackSimBtn) fallbackSimBtn.hidden = !showFallbackSim;
      statusBannerEl.hidden = false;
    },
    setModeBadge(text) {
      if (modeBadgeEl) modeBadgeEl.textContent = text;
    },
    syncVoice(muted) {
      if (!voiceBtn) return;
      voiceBtn.innerHTML = getVoiceIconSvg(muted);
      voiceBtn.classList.toggle('is-muted', muted);
      voiceBtn.title = muted ? 'Włącz komunikaty głosowe' : 'Wycisz komunikaty głosowe';
      voiceBtn.setAttribute('aria-pressed', muted ? 'true' : 'false');
    },
    syncViewMode(mode) {
      if (!viewModeBtn) return;
      viewModeBtn.textContent = mode === '3d' ? '3D' : '2D';
      viewModeBtn.title = mode === '3d' ? 'Przełącz na widok 2D (północ u góry)' : 'Przełącz na widok 3D (kierunek jazdy)';
    },
    syncSimSpeed(mult) {
      if (simSpeedBtn) simSpeedBtn.textContent = `${mult}x`;
    },
    syncRecenter(followCamera) {
      if (recenterBtn) recenterBtn.hidden = followCamera;
    },
    updateMapVisuals(coords, st) {
      updatePuck(st);
      updateRouteProgress(coords, st);
      renderState(st);
    }
  };
}
