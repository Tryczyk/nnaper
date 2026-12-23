import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  executeRouteCalculation,
  filterAlternativesForSelectedObstacles,
  hasUserSelectedObstacles,
  requestOsrmRoutesForCoords
} from '../../web/src/features/routing/route-calculator.js';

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

  it('shows Bez przeszkód (calm) variant only when user selected obstacles or avoid points', async () => {
    expect(hasUserSelectedObstacles({}, [])).toBe(false);
    expect(hasUserSelectedObstacles({ aversion_speed_bumps: 8 }, [])).toBe(true);
    expect(hasUserSelectedObstacles({}, [{ lon: 18.61, lat: 54.36, radius_m: 300 }])).toBe(true);

    const rawAlts = [
      { id: 'fastest', label: 'Najszybsza', distance_m: 3000, duration_s: 210, coordinates: [[18.6, 54.35], [18.65, 54.37]] },
      { id: 'calm', label: 'Bez przeszkód', distance_m: 3500, duration_s: 260, coordinates: [[18.6, 54.35], [18.62, 54.36], [18.65, 54.37]] }
    ];
    expect(filterAlternativesForSelectedObstacles(rawAlts, {}, []).map((a) => a.id)).toEqual(['fastest']);
    expect(filterAlternativesForSelectedObstacles(rawAlts, { aversion_intersections: 7 }, []).map((a) => a.id)).toEqual(['fastest', 'calm']);

    const payload = {
      status: 'ok',
      source: 'local_graph',
      distance_m: 3000,
      duration_s: 210,
      coordinates: [[18.6, 54.35], [18.65, 54.37]],
      legs: [{ distance_m: 3000, duration_s: 210, coordinates: [[18.6, 54.35], [18.65, 54.37]] }],
      obstacles: { new_roads_percent: 50 },
      alternatives: rawAlts
    };
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      headers: { get: () => 'application/json' },
      text: async () => JSON.stringify(payload),
      json: async () => payload
    }));

    // 1. Without obstacles checked -> 'calm' is suppressed, alternatives cards stay hidden
    const argsNoObs = makeBaseArgs({ routePreferences: {}, routeAvoidPoints: [] });
    argsNoObs.alternativesContainer.hidden = true;
    await executeRouteCalculation(argsNoObs);
    expect(argsNoObs.layerRenderer.renderAlternativePolylines).not.toHaveBeenCalled();
    expect(argsNoObs.alternativesContainer.hidden).toBe(true);
    expect(argsNoObs.onRouteResolved.mock.calls[0][0].alternatives.map((a) => a.id)).toEqual(['fastest']);

    // 2. With obstacle checked -> both 'fastest' and 'calm' ('Bez przeszkód') render
    const argsWithObs = makeBaseArgs({ routePreferences: { aversion_speed_bumps: 9 }, routeAvoidPoints: [] });
    await executeRouteCalculation(argsWithObs);
    expect(argsWithObs.layerRenderer.renderAlternativePolylines).toHaveBeenCalledTimes(1);
    expect(argsWithObs.alternativesContainer.hidden).toBe(false);
    expect(argsWithObs.alternativesContainer.textContent).toContain('Bez przeszkód');
  });
});
