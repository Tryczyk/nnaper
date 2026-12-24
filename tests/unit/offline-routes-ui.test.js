import { describe, expect, it, vi } from 'vitest';

let routes = [];
vi.mock('../../web/src/mobile/offline-routes-store.js', () => ({
  getOfflineRoutesStore: () => ({
    listRoutes: async () => routes,
    deleteRoute: async (id) => { routes = routes.filter((r) => r.id !== id); }
  })
}));

import { mountOfflineRoutesUI } from '../../web/src/features/routing/offline-routes-ui.jsx';

describe('routing/offline-routes-ui', () => {
  it('lists saved routes, loads and deletes them, and hides the empty section', async () => {
    routes = [
      { id: 'a', label: '<b>Dom</b>', distance_m: 1234, duration_s: 300, saved_at: '2026-06-15T10:00:00Z' },
      { id: 'b', distance_m: 5000, duration_s: 10 }
    ];
    document.body.innerHTML = '<div id="s" hidden><div class="offline-routes-list"></div></div>';
    const sectionEl = document.getElementById('s');
    const onLoadOfflineRoute = vi.fn();
    const ui = mountOfflineRoutesUI({ sectionEl, onLoadOfflineRoute });
    await ui.refresh();

    expect(sectionEl.hidden).toBe(false);
    expect([...sectionEl.querySelectorAll('.saved-route-name')].map((n) => n.textContent)).toEqual(['<b>Dom</b>', 'Trasa offline']);
    expect(sectionEl.querySelector('.saved-route-meta').textContent).toBe('1.2 km · 5 min · 15.06.2026');
    sectionEl.querySelector('.offline-route-load').click();
    expect(onLoadOfflineRoute).toHaveBeenCalledWith(expect.objectContaining({ id: 'a' }));

    for (const left of [1, 0]) {
      sectionEl.querySelector('.offline-route-del').click();
      await vi.waitFor(() => expect(sectionEl.querySelectorAll('.offline-route-row')).toHaveLength(left));
    }
    expect(sectionEl.hidden).toBe(true);
  });
});
