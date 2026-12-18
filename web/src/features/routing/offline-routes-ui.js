import { escapeHtml, showToast } from '../../core/dom.js';
import { getOfflineRoutesStore } from '../../mobile/offline-routes-store.js';

export function mountOfflineRoutesUI({
  btnSaveOffline,
  sectionEl,
  getActiveRoute,
  onLoadOfflineRoute
}) {
  const store = getOfflineRoutesStore();

  async function renderList() {
    if (!sectionEl) return;
    const listEl = sectionEl.querySelector('.offline-routes-list') || sectionEl;
    const routes = await store.listRoutes().catch(() => []);
    listEl.innerHTML = '';

    if (!routes.length) {
      sectionEl.hidden = true;
      return;
    }
    sectionEl.hidden = false;

    routes.forEach((rt) => {
      const row = document.createElement('div');
      row.className = 'saved-route-row offline-route-row';
      const distKm = ((Number(rt.distance_m) || 0) / 1000).toFixed(1);
      const min = Math.max(1, Math.round((Number(rt.duration_s) || 0) / 60));
      const dt = rt.saved_at ? new Date(rt.saved_at).toLocaleDateString('pl-PL') : '';
      row.innerHTML = `
        <button type="button" class="saved-route-load offline-route-load">
          <span class="saved-route-name">${escapeHtml(rt.label || 'Trasa offline')}</span>
          <span class="saved-route-meta">${distKm} km · ${min} min${dt ? ` · ${escapeHtml(dt)}` : ''}</span>
        </button>
        <button type="button" class="saved-item-del offline-route-del" aria-label="Usuń trasę offline" title="Usuń trasę offline">&times;</button>
      `;
      row.querySelector('.offline-route-load')?.addEventListener('click', () => {
        onLoadOfflineRoute?.(rt);
      });
      row.querySelector('.offline-route-del')?.addEventListener('click', async () => {
        await store.deleteRoute(rt.id).catch(() => {});
        renderList();
      });
      listEl.appendChild(row);
    });
  }

  btnSaveOffline?.addEventListener('click', async () => {
    const active = getActiveRoute?.();
    if (!active || !Array.isArray(active.coordinates) || active.coordinates.length < 2) {
      showToast('Najpierw wyznacz trasę do zapisu offline.');
      return;
    }
    btnSaveOffline.disabled = true;
    try {
      const saved = await store.saveRoute({
        coordinates: active.coordinates,
        steps: active.steps,
        cameras: active.cameras,
        distance_m: active.distance ?? active.distanceM,
        duration_s: active.duration ?? active.durationS,
        points: active.points
      });
      showToast(`Zapisano trasę offline: ${saved.label}`);
      await renderList();
    } catch (err) {
      showToast(err?.message || 'Nie udało się zapisać trasy offline.');
    } finally {
      btnSaveOffline.disabled = false;
    }
  });

  renderList();
  return { refresh: renderList };
}
