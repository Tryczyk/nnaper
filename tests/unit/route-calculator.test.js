import { beforeEach, describe, expect, it, vi } from 'vitest';
import { executeRouteCalculation, requestOsrmRoutesForCoords } from '../../web/src/features/routing/route-calculator.js';

function makeBaseArgs(overrides = {}) {
  const statsEl = document.createElement('div');
  return {
    map: { fitBounds: vi.fn() },
    calculationId: 1,
    getCurrentCalcId: () => 1,
    forceAutoGenerate: false,
    getRoutePoints: () => [
      { place: { lon: 18.6, lat: 54.35, name: 'A' } },
      { place: { lon: 18.65, lat: 54.37, name: 'B' } }
    ],
    setPointsTrimmedToStart: vi.fn(),
    autoRouteConfig: { enabled: false, target_km: 15, target_minutes: 0, return_to_start: true },
    routeAvoidPoints: [],
    routePreferences: {},
    layerRenderer: {
      clearInlineRouteLayer: vi.fn(),
      clearInlineRouteMarkers: vi.fn(),
      renderCalculatedLegs: vi.fn(() => [{ distance: 1200, duration: 90, geometry: { coordinates: [[18.6, 54.35], [18.65, 54.37]] } }]),
      renderAlternativePolylines: vi.fn()
    },
    briefing: {
      renderRouteStatsWithFuel: vi.fn()
    },
    routePlannerStats: statsEl,
    alternativesContainer: document.createElement('div'),
    onSelectAlternative: vi.fn(),
    onRouteResolved: vi.fn(),
    onRouteCleared: vi.fn(),
    ...overrides
  };
}

describe('route-calculator', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it('aborted calculation exits silently without calling OSRM fallback', async () => {
    const controller = new AbortController();
    const fetchMock = vi.fn().mockImplementation(() => {
      controller.abort();
      const err = new Error('Aborted');
      err.name = 'AbortError';
      return Promise.reject(err);
    });
    vi.stubGlobal('fetch', fetchMock);

    const args = makeBaseArgs({ signal: controller.signal });
    await executeRouteCalculation(args);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(args.onRouteCleared).not.toHaveBeenCalled();
    expect(args.onRouteResolved).not.toHaveBeenCalled();
  });

  it('renders critical warning banner when API returns straight_line source', async () => {
    const payload = {
      status: 'ok',
      source: 'straight_line',
      warnings: ['Awaryjna linia prosta: graf dróg oraz OSRM były niedostępne.'],
      distance_m: 4200,
      duration_s: 340,
      coordinates: [[18.6, 54.35], [18.65, 54.37]],
      legs: [{ distance_m: 4200, duration_s: 340, coordinates: [[18.6, 54.35], [18.65, 54.37]] }],
      obstacles: { new_roads_percent: 100 }
    };
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      headers: { get: () => 'application/json' },
      text: async () => JSON.stringify(payload),
      json: async () => payload
    }));

    const args = makeBaseArgs();
    await executeRouteCalculation(args);

    const banner = args.routePlannerStats.querySelector('.route-warning-banner--critical');
    expect(banner).not.toBeNull();
    expect(banner.textContent).toContain('Awaryjna linia prosta');
    expect(args.onRouteResolved).toHaveBeenCalledTimes(1);
  });

  it('does not attempt OSRM fallback for single-point auto_generate when API fails', async () => {
    const fetchMock = vi.fn().mockRejectedValue(new Error('API down'));
    vi.stubGlobal('fetch', fetchMock);

    const args = makeBaseArgs({
      forceAutoGenerate: true,
      getRoutePoints: () => [{ place: { lon: 18.6, lat: 54.35, name: 'Start' } }]
    });
    await executeRouteCalculation(args);

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(args.onRouteCleared).toHaveBeenCalledTimes(1);
    expect(args.onRouteResolved).not.toHaveBeenCalled();
    expect(args.routePlannerStats.textContent).toContain('Nie udało się wygenerować trasy automatycznej');
  });

  it('distinguishes OSRM NoRoute HTTP 400 from generic server errors', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: false,
      status: 400,
      json: async () => ({ code: 'NoRoute', message: 'Impossible route between points' })
    }));

    await expect(requestOsrmRoutesForCoords('18.6,54.35;18.65,54.37')).rejects.toThrow(
      'Brak połączenia drogowego między wybranymi punktami.'
    );
  });
});
