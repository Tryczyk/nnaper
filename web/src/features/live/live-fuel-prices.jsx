import { apiJson } from '../../core/api.js';
import { sanitizeHttpUrl } from '../../core/dom.js';
import { renderInto } from '../../core/react-root.jsx';

const FUELS = [
  { key: 'pb95', label: 'Pb95' },
  { key: 'pb98', label: 'Pb98' },
  { key: 'diesel', label: 'Diesel (ON)' }
];

const REFRESH_MS = 30 * 60 * 1000;

const formatPrice = (v) => Number(v).toFixed(2).replace('.', ',');

function formatDay(iso) {
  const [y, m, d] = String(iso || '').split('-');
  return d ? `${d}.${m}.${y}` : '';
}

function PriceChange({ current, previous }) {
  if (!Number.isFinite(previous)) return null;
  const diff = Math.round((current - previous) * 100);
  if (diff === 0) return <span className="fuel-change">bez zmian</span>;
  return (
    <span className={`fuel-change ${diff > 0 ? 'is-up' : 'is-down'}`}>
      {`${diff > 0 ? '+' : '−'}${Math.abs(diff)} gr`}
    </span>
  );
}

function ExternalLink({ url, children }) {
  const safe = sanitizeHttpUrl(url);
  return safe ? <a href={safe} target="_blank" rel="noopener noreferrer">{children}</a> : children;
}

export function FuelPrices({ data }) {
  const { current, previous, upcoming } = data || {};
  const source = (
    <div className="fuel-note">
      Źródło: <ExternalLink url={data?.source_url}>{data?.source}</ExternalLink>
    </div>
  );
  if (!current) {
    return (
      <>
        <div className="fuel-note">Brak obowiązującej ceny maksymalnej paliw.</div>
        {source}
      </>
    );
  }
  return (
    <>
      <div className="fuel-tiles">
        {FUELS.map(({ key, label }) => (
          <div className="fuel-tile" key={key}>
            <span className="fuel-name">{label}</span>
            <strong className="fuel-price">{`${formatPrice(current[key])} zł`}</strong>
            <PriceChange current={current[key]} previous={previous?.[key]} />
          </div>
        ))}
      </div>
      {upcoming && (
        <div className="fuel-note fuel-upcoming">
          {`Od ${formatDay(upcoming.valid_from)}: `}
          {FUELS.map(({ key, label }, i) => (
            <span key={key}>
              {`${i ? ' · ' : ''}${label} `}
              <strong>{formatPrice(upcoming[key])}</strong>
            </span>
          ))}
        </div>
      )}
      <div className="fuel-note">
        {`Najwyższe dozwolone ceny za litr w całej Polsce od ${formatDay(current.valid_from)}`}
        {current.monitor_polski && <> (<ExternalLink url={current.url}>{current.monitor_polski}</ExternalLink>)</>}
        . Stacja może sprzedawać taniej. LPG nie jest objęte limitem.
      </div>
      {source}
    </>
  );
}

export function createFuelPricesController(el) {
  let loadedAt = 0;
  let loading = false;

  async function load() {
    if (!el || loading || Date.now() - loadedAt < REFRESH_MS) return;
    loading = true;
    try {
      renderInto(el, <FuelPrices data={await apiJson('/api/live/fuel-prices', { skipAuthEvent: true })} />);
      loadedAt = Date.now();
    } catch {
      if (!loadedAt) renderInto(el, <div className="fuel-note">Nie udało się pobrać cen paliw. Otwórz panel ponownie za chwilę.</div>);
    } finally {
      loading = false;
    }
  }

  return { load };
}
