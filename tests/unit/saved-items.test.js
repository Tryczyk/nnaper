import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

let mockAuthed = true;
vi.mock('../../web/src/features/auth/session.js', () => ({
  isAuthenticated: () => mockAuthed
}));

import { mountSavedItemsPlannerUI } from '../../web/src/features/routing/saved-items-ui.jsx';
import {
  normalizeSavedRoutePayload,
  resetSavedItemsCacheForTests
} from '../../web/src/features/routing/saved-items.js';

describe('routing/saved-items', () => {
  beforeEach(() => {
    resetSavedItemsCacheForTests();
    mockAuthed = true;
    document.body.innerHTML = `
      <div id="route-saved-places-bar"></div>
      <div id="route-saved-routes-section"><div class="saved-routes-list"></div></div>
      <button type="button" id="btn-route-save-current"></button>
    `;
  });

  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = '';
  });

  it('normalizes route waypoints, preferences and avoid zones for persistence', () => {
    const payload = normalizeSavedRoutePayload(
      '  Do Pracy  ',
      [
        { place: { name: 'Dom', lat: '54.352', lon: '18.6466' } },
        { place: null },
        { place: { display_name: 'Biuro Gdańsk', lat: 54.4419, lon: 18.5601 } }
      ],
      { avoid_highways: true },
      [{ lon: 18.6, lat: 54.4, radius_m: 400 }],
      { distance: 12450, duration: 920 }
    );
    expect(payload.name).toBe('Do Pracy');
    expect(payload.waypoints).toHaveLength(2);
    expect(payload.waypoints[0]).toMatchObject({ name: 'Dom', lat: 54.352, lon: 18.6466 });
    expect(payload.avoid_points).toEqual([{ lon: 18.6, lat: 54.4, radius_m: 400 }]);
    expect(payload.distance_m).toBe(12450);
  });

  it('hides saved sections when logged out and renders places/routes when logged in', async () => {
    mockAuthed = false;
    const placesBar = document.getElementById('route-saved-places-bar');
    const routesSection = document.getElementById('route-saved-routes-section');
    const btnSave = document.getElementById('btn-route-save-current');

    mountSavedItemsPlannerUI({
      placesBar,
      routesSection,
      btnSaveRoute: btnSave,
      getRouteState: () => ({ points: [] })
    });
    expect(placesBar.hidden).toBe(true);
    expect(routesSection.hidden).toBe(true);
    expect(btnSave.hidden).toBe(true);

    mockAuthed = true;
    vi.spyOn(globalThis, 'fetch').mockImplementation((url) => {
      if (String(url).includes('/api/saved/places')) {
        return Promise.resolve(new Response(JSON.stringify({
          places: [{ place_id: 'p1', name: 'Dom', icon: 'home', address: 'Gdańsk', lat: 54.35, lon: 18.64 }]
        }), { status: 200 }));
      }
      return Promise.resolve(new Response(JSON.stringify({
        routes: [{ route_id: 'r1', name: 'Trasa 1', distance_m: 5000, duration_s: 360, waypoints: [{}, {}] }]
      }), { status: 200 }));
    });

    const onSelectSavedPlace = vi.fn();
    const onLoadSavedRoute = vi.fn();
    const ctrl = mountSavedItemsPlannerUI({
      placesBar,
      routesSection,
      btnSaveRoute: btnSave,
      getRouteState: () => ({ points: [] }),
      onSelectSavedPlace,
      onLoadSavedRoute
    });
    await ctrl.refresh();

    expect(placesBar.hidden).toBe(false);
    expect(placesBar.textContent).toContain('Dom');
    expect(routesSection.textContent).toContain('Trasa 1');

    placesBar.querySelector('.saved-place-pick')?.click();
    routesSection.querySelector('.saved-route-load')?.click();
    expect(onSelectSavedPlace).toHaveBeenCalledTimes(1);
    expect(onLoadSavedRoute).toHaveBeenCalledTimes(1);
  });
});
