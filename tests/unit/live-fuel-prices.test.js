import { describe, expect, it } from 'vitest';
import { createElement } from 'react';
import { renderInto } from '../../web/src/core/react-root.jsx';
import { FuelPrices } from '../../web/src/features/live/live-fuel-prices.jsx';

const price = (valid_from, pb95, pb98, diesel, extra = {}) => ({ valid_from, pb95, pb98, diesel, ...extra });

function render(data) {
  const el = document.createElement('div');
  renderInto(el, createElement(FuelPrices, { data }));
  return el;
}

describe('live/fuel-prices', () => {
  it('shows current prices, daily change and prices announced for the next day', () => {
    const el = render({
      current: price('2026-12-23', 5.92, 6.55, 6.91, { monitor_polski: 'M.P. 2026 poz. 1257', url: 'https://monitorpolski.gov.pl/a.pdf' }),
      previous: price('2026-12-22', 5.93, 6.55, 6.8),
      upcoming: price('2026-12-24', 5.93, 6.57, 6.97),
      source: 'finwire.pl',
      source_url: 'https://finwire.pl/ceny-paliw'
    });
    expect([...el.querySelectorAll('.fuel-price')].map((n) => n.textContent)).toEqual(['5,92 zł', '6,55 zł', '6,91 zł']);
    expect([...el.querySelectorAll('.fuel-change')].map((n) => n.textContent)).toEqual(['−1 gr', 'bez zmian', '+11 gr']);
    expect(el.querySelector('.fuel-upcoming').textContent).toContain('24.12.2026');
    expect(el.textContent).toContain('Obowiązuje od 23.12.2026');
    expect(el.textContent).not.toContain('Źródło:');
    expect(el.textContent).not.toContain('Najwyższe dozwolone ceny');
    expect(el.querySelector('.fuel-chart-table')).toBeNull();
  });

  it('says so when no maximum price is in force and never renders unsafe markup', () => {
    const el = render({ current: null, source: '<img src=x>', source_url: 'javascript:alert(1)' });
    expect(el.textContent).toContain('Brak obowiązującej ceny');
    expect(el.querySelector('img, a, .fuel-price')).toBeNull();
  });
});
