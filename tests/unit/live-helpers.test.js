import { describe, expect, it } from 'vitest';
import {
  advanceScheduledFeatures,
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
import {
  buildAirQualityPopup,
  buildWeatherPopup
} from '../../web/src/features/live/live-popups.js';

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

  it('smoothly advances virtual scheduled vehicles along seg_path and respects dwell time', () => {
    const base = [{
      type: 'Feature',
      id: 'gtfs:gdynia:T1',
      geometry: { type: 'Point', coordinates: [18.5, 54.5] },
      properties: {
        route: '21',
        heading: 90,
        seg_path: [[18.5, 54.5], [18.52, 54.5], [18.52, 54.52]],
        seg_rem_sec: 10,
        dwell_rem_sec: 2
      }
    }];

    // While dwelling (elapsed <= 2s), stays at start and strips seg_path
    const atDwell = advanceScheduledFeatures(base, 2);
    expect(atDwell[0].geometry.coordinates).toEqual([18.5, 54.5]);
    expect(atDwell[0].properties.seg_path).toBeUndefined();

    // After 7s (5s moving = 50% of 10s), moves onto the L-shape corner (near lon 18.52)
    const atMid = advanceScheduledFeatures(base, 7);
    expect(atMid[0].geometry.coordinates[0]).toBeGreaterThan(18.515);
    expect(atMid[0].properties.seg_path).toBeUndefined();

    // After 15s (clamped at 100%), arrives at final stop [18.52, 54.52] heading north (~0 deg)
    const atEnd = advanceScheduledFeatures(base, 15);
    expect(atEnd[0].geometry.coordinates).toEqual([18.52, 54.52]);
    expect(atEnd[0].properties.heading).toBe(0);
  });

  it('omits voivodeship, position and duplicate source from IMGW weather and GIOŚ air quality popups', () => {
    const weatherEl = buildWeatherPopup(
      { station: 'Gdańsk Świbno', temp_label: '14.2°C', wind_kmh: 18, wind_dir_deg: 270, source: 'IMGW-PIB' },
      [18.9333, 54.3333]
    );
    expect(weatherEl.textContent).toContain('Gdańsk Świbno');
    expect(weatherEl.textContent).not.toContain('Pozycja:');
    expect(weatherEl.textContent).not.toContain('Źródło:');
    expect(weatherEl.textContent).not.toContain('Województwo:');

    const aqiEl = buildAirQualityPopup(
      { name: 'Gdańsk Wrzeszcz', city: 'Gdańsk', voivodeship: 'pomorskie', index_label: 'Dobry', pm10_label: '18 µg/m³', source: 'GIOŚ' },
      [18.606, 54.38]
    );
    expect(aqiEl.textContent).toContain('Gdańsk Wrzeszcz');
    expect(aqiEl.textContent).not.toContain('pomorskie');
    expect(aqiEl.textContent).not.toContain('Województwo:');
    expect(aqiEl.textContent).not.toContain('Pozycja:');
    expect(aqiEl.textContent).not.toContain('Źródło:');
  });
});
