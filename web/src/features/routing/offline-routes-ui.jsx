import { showToast } from '../../core/dom.js';
import { renderInto } from '../../core/react-root.jsx';
import { getOfflineRoutesStore } from '../../mobile/offline-routes-store.js';

function OfflineRouteList({ routes, onLoad, onDelete }) {
  return routes.map((rt) => {
    const distKm = ((Number(rt.distance_m) || 0) / 1000).toFixed(1);
    const min = Math.max(1, Math.round((Number(rt.duration_s) || 0) / 60));
    const dt = rt.saved_at ? new Date(rt.saved_at).toLocaleDateString('pl-PL') : '';
    return (
      <div className="saved-route-row offline-route-row" key={rt.id}>
        <button type="button" className="saved-route-load offline-route-load" onClick={() => onLoad(rt)}>
          <span className="saved-route-name">{rt.label || 'Trasa offline'}</span>
          <span className="saved-route-meta">{`${distKm} km · ${min} min${dt ? ` · ${dt}` : ''}`}</span>
        </button>
        <button type="button" className="saved-item-del offline-route-del" aria-label="Usuń trasę offline" title="Usuń trasę offline" onClick={() => onDelete(rt)}>&times;</button>
      </div>
    );
  });
}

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
    sectionEl.hidden = !routes.length;
    renderInto(listEl, <OfflineRouteList
      routes={routes}
      onLoad={(rt) => onLoadOfflineRoute?.(rt)}
      onDelete={async (rt) => {
        await store.deleteRoute(rt.id).catch(() => {});
        renderList();
      }}
    />);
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
