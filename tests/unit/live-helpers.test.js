import { describe, expect, it } from 'vitest';
import {
  computeAircraftRadiusNmFromBounds,
  computeTripFuelEstimate,
  formatAgePL,
  formatAltitude,
  formatHeading,
  formatRadarTime,
  formatSpeedWithKnots,
  formatVerticalRate,
  translateAISNavStatusPL,
  translateAISShipTypePL
} from '../../web/src/features/live/live-helpers.js';

describe('features/live/live-helpers', () => {
  it('formats aircraft altitude and ground state cleanly', () => {
    expect(formatAltitude(0, 0, true)).toBe('Na ziemi');
    expect(formatAltitude(10000, 32808, false)).toContain('m');
    expect(formatAltitude(10000, 32808, false)).toContain('ft');
    expect(formatAltitude(NaN, NaN, false)).toBe('--');
  });

  it('formats speed, vertical rate, heading, and radar timestamps', () => {
    expect(formatSpeedWithKnots(500, 270)).toBe('500 km/h (270.0 kt)');
    expect(formatVerticalRate(0)).toContain('Poziomy');
    expect(formatVerticalRate(1250)).toBe('+1250 ft/min');
    expect(formatVerticalRate(-800)).toBe('-800 ft/min');
    expect(formatHeading(0)).toBe('0° (N)');
    expect(formatHeading(90)).toBe('90° (E)');
    expect(formatHeading(270)).toBe('270° (W)');
    expect(formatRadarTime(0)).toBe('--:--');
    expect(formatRadarTime(1700000000)).toMatch(/^\d{2}:\d{2}$/);
  });

  it('computes trip fuel liters and cost accurately', () => {
    const est = computeTripFuelEstimate(200, 7.5, 6.4);
    expect(est.liters).toBe(15);
    expect(est.cost).toBe(96);
    expect(computeTripFuelEstimate(-10, 7, 6)).toEqual({ liters: 0, cost: 0 });
  });

  it('clamps aircraft ADS-B radius from map bounds to [25, 250] NM', () => {
    const tiny = { getNorth: () => 54.36, getSouth: () => 54.34, getEast: () => 18.66, getWest: () => 18.64 };
    const huge = { getNorth: () => 70, getSouth: () => 40, getEast: () => 40, getWest: () => 0 };
    expect(computeAircraftRadiusNmFromBounds(tiny)).toBe(25);
    expect(computeAircraftRadiusNmFromBounds(huge)).toBe(250);
  });

  it('translates AIS ship types, navigational statuses, and signal age to Polish', () => {
    expect(translateAISShipTypePL(70)).toBe('Statek towarowy (Cargo)');
    expect(translateAISShipTypePL(80)).toBe('Tankowiec');
    expect(translateAISShipTypePL(60)).toBe('Statek pasażerski / Prom');
    expect(translateAISShipTypePL(37)).toBe('Jacht / Rekreacyjny');
    expect(translateAISNavStatusPL(0)).toContain('W drodze');
    expect(translateAISNavStatusPL(5)).toContain('Zacumowany');
    expect(formatAgePL(35)).toBe('35 s temu');
    expect(formatAgePL(180)).toBe('3 min temu');
    expect(formatAgePL(3900)).toBe('1 godz. 5 min temu');
  });
});
