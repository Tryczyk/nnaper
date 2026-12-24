import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  clearRouteAlternativesCards,
  renderRouteAlternativesCards
} from '../../web/src/features/routing/route-alternatives-ui.jsx';

describe('routing/route-alternatives-ui', () => {
  beforeEach(() => {
    document.body.innerHTML = '<div id="route-alternatives-container" hidden></div>';
  });

  afterEach(() => {
    document.body.innerHTML = '';
  });

  it('hides container when fewer than 2 alternatives exist', () => {
    const container = document.getElementById('route-alternatives-container');
    renderRouteAlternativesCards({
      container,
      alternatives: [{ id: 'fastest', label: 'Najszybsza', distance_m: 1000, duration_s: 60 }],
      activeId: 'fastest'
    });
    expect(container.hidden).toBe(true);
  });

  it('renders comparison cards and invokes onSelect when clicked', () => {
    const container = document.getElementById('route-alternatives-container');
    const onSelect = vi.fn();
    const alts = [
      { id: 'fastest', label: 'Najszybsza', distance_m: 4000, duration_s: 300, new_roads_m: 200, new_roads_percent: 5, speed_cameras_count: 0, opp_count: 2, obstacles: { speed_bumps: 3 } },
      { id: 'discovery', label: 'Odkrywcza', distance_m: 4600, duration_s: 360, new_roads_m: 4100, new_roads_percent: 89, speed_cameras_count: 1, opp_count: 0, obstacles: { speed_bumps: 0 } }
    ];

    renderRouteAlternativesCards({ container, alternatives: alts, activeId: 'fastest', onSelect });
    expect(container.hidden).toBe(false);
    const cards = container.querySelectorAll('.route-alt-card');
    expect(cards).toHaveLength(2);
    expect(cards[0].classList.contains('is-active')).toBe(true);
    expect(cards[1].textContent).toContain('+4.1 km nowych');
    expect(cards[0].textContent).toContain('Fotoradary: 0 · OPP: 2');
    expect(cards[1].textContent).toContain('Fotoradary: 1');

    cards[1].click();
    expect(onSelect).toHaveBeenCalledWith(alts[1]);

    clearRouteAlternativesCards(container);
    expect(container.hidden).toBe(true);
  });
});
