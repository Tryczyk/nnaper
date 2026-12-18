import { describe, expect, it } from 'vitest';
import {
  buildUpcomingTurnList,
  computeBearingDeg,
  computeRouteCumDist,
  formatNavDistance,
  formatNavDuration,
  normalizeRouteSteps,
  projectPointOnPolyline,
  resolveNavTheme,
  resolveNavigationState,
  synthesizeFallbackStepsFromCoords
} from '../../web/src/features/navigation/nav-math.js';

describe('navigation/nav-math', () => {
  it('computes cardinal bearings accurately', () => {
    expect(Math.round(computeBearingDeg(54.35, 18.60, 54.36, 18.60))).toBe(0);
    expect(Math.round(computeBearingDeg(54.35, 18.60, 54.35, 18.62))).toBe(90);
    expect(Math.round(computeBearingDeg(54.36, 18.60, 54.35, 18.60))).toBe(180);
    expect(Math.round(computeBearingDeg(54.35, 18.62, 54.35, 18.60))).toBe(270);
  });

  it('projects GPS position onto route polyline and detects off-route distance', () => {
    const coords = [
      [18.6000, 54.3500],
      [18.6000, 54.3550], // ~556 m north
      [18.6080, 54.3550]  // ~520 m east
    ];
    const cumDist = computeRouteCumDist(coords);
    const onRoute = projectPointOnPolyline(54.3525, 18.6000, coords, cumDist, 0);
    expect(onRoute.distToRouteM).toBeLessThan(2);
    expect(onRoute.segmentIndex).toBe(0);
    expect(onRoute.alongRouteM).toBeGreaterThan(250);

    // ~130 m west of vertical segment -> off-route
    const offRoute = projectPointOnPolyline(54.3525, 18.5980, coords, cumDist, 0);
    expect(offRoute.distToRouteM).toBeGreaterThan(100);
  });

  it('synthesizes fallback turn-by-turn steps from L-shaped route coordinates', () => {
    const coords = [
      [18.6000, 54.3500],
      [18.6000, 54.3540],
      [18.6060, 54.3540]
    ];
    const steps = synthesizeFallbackStepsFromCoords(coords, 830, 60);
    expect(steps.length).toBe(3);
    expect(steps[0].maneuver).toBe('depart');
    expect(steps[1].maneuver).toBe('right');
    expect(steps[2].maneuver).toBe('arrive');
  });

  it('resolves active step, off-route, arrival, speed limit, and upcoming speed camera', () => {
    const coords = [
      [18.6000, 54.3500],
      [18.6000, 54.3550],
      [18.6080, 54.3550]
    ];
    const cumDist = computeRouteCumDist(coords);
    const steps = normalizeRouteSteps([
      { maneuver: 'depart', instruction: 'Ruszaj w ul. Polna', road_name: 'ul. Polna', speed_limit_kmh: 50, coord_index: 0, distance_m: cumDist[1], duration_s: 40 },
      { maneuver: 'right', instruction: 'Skręć w prawo w ul. Morska', road_name: 'ul. Morska', speed_limit_kmh: 70, coord_index: 1, distance_m: cumDist[2] - cumDist[1], duration_s: 30 },
      { maneuver: 'arrive', instruction: 'Dojechałeś do celu', coord_index: 2, distance_m: 0, duration_s: 0 }
    ], coords, cumDist, cumDist[2], 70);

    const navRoute = {
      coords,
      cumDist,
      distanceM: cumDist[2],
      durationS: 70,
      steps,
      cameras: [{ label: 'Fotoradar CANARD', km_from_start: 0.45, maxspeed: '50', road_ref: 'DK91' }]
    };

    const stStart = resolveNavigationState({ lat: 54.3525, lon: 18.6000, speedMs: 13.9, headingDeg: 2, timestampMs: 1000 }, navRoute);
    expect(stStart.nextStep.maneuver).toBe('right');
    expect(stStart.currentRoadName).toBe('ul. Polna');
    expect(stStart.speedLimitKmh).toBe(50);
    expect(stStart.speedKmh).toBe(50);
    expect(stStart.offRoute).toBe(false);
    expect(stStart.arrived).toBe(false);
    expect(stStart.upcomingCamera?.label).toBe('Fotoradar CANARD');
    expect(stStart.upcomingCamera?.distanceM).toBeGreaterThan(100);

    const stArrive = resolveNavigationState({ lat: 54.3550, lon: 18.6079, speedMs: 2, headingDeg: 90, timestampMs: 50000 }, navRoute, stStart);
    expect(stArrive.arrived).toBe(true);
    expect(stArrive.currentRoadName).toBe('ul. Morska');
    expect(stArrive.speedLimitKmh).toBe(70);

    const stOff = resolveNavigationState({ lat: 54.3525, lon: 18.5970, speedMs: 10, headingDeg: 0, timestampMs: 60000 }, navRoute);
    expect(stOff.offRoute).toBe(true);
  });

  it('formats Polish distances and durations cleanly', () => {
    expect(formatNavDistance(244)).toBe('240 m');
    expect(formatNavDistance(1450)).toBe('1,5 km');
    expect(formatNavDistance(12400)).toBe('12 km');
    expect(formatNavDuration(900)).toBe('15 min');
    expect(formatNavDuration(4500)).toBe('1 h 15 min');
  });

  it('builds upcoming turn list from active step and resolves auto day/night HUD theme', () => {
    const steps = [
      { maneuver: 'depart', instruction: 'Ruszaj', road_name: 'ul. A', alongM: 0, distance_m: 300 },
      { maneuver: 'right', instruction: 'Skręć w prawo', road_name: 'ul. B', alongM: 300, distance_m: 500 },
      { maneuver: 'arrive', instruction: 'Cel', road_name: '', alongM: 800, distance_m: 0 }
    ];
    const list = buildUpcomingTurnList(steps, 1, 120);
    expect(list.length).toBe(2);
    expect(list[0].instruction).toBe('Skręć w prawo');
    expect(list[0].distanceToStepM).toBe(180);
    expect(list[1].distanceToStepM).toBe(680);

    expect(resolveNavTheme('day', 23)).toBe('day');
    expect(resolveNavTheme('night', 12)).toBe('night');
    expect(resolveNavTheme('auto', 6)).toBe('day');
    expect(resolveNavTheme('auto', 19)).toBe('day');
    expect(resolveNavTheme('auto', 20)).toBe('night');
    expect(resolveNavTheme('auto', 4)).toBe('night');
  });
});
