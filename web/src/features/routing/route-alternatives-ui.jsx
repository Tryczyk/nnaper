import { renderInto } from '../../core/react-root.jsx';

function RouteAlternativeCard({ alt, idx, isActive, onSelect }) {
  const distKm = ((Number(alt.distance_m) || 0) / 1000).toFixed(1);
  const min = Math.max(1, Math.round((Number(alt.duration_s) || 0) / 60));
  const newKm = ((Number(alt.new_roads_m) || 0) / 1000).toFixed(1);
  const cams = Number(alt.speed_cameras_count || 0);
  const opp = Number(alt.opp_count || 0);
  const bumps = Number(alt.obstacles?.speed_bumps || 0);

  return (
    <button
      type="button"
      className={`route-alt-card ${isActive ? 'is-active' : ''}`}
      data-alt-id={alt.id || String(idx)}
      aria-pressed={isActive}
      onClick={() => onSelect?.(alt)}
    >
      <div className="route-alt-card-top">
        <span className="route-alt-label">{alt.label || `Wariant ${idx + 1}`}</span>
        <span className="route-alt-time">{`${min} min · ${distKm} km`}</span>
      </div>
      <div className="route-alt-card-meta">
        <span className="route-alt-new">{`+${newKm} km nowych (${Math.round(Number(alt.new_roads_percent || 0))}%)`}</span>
        <span>{`Fotoradary: ${cams}${opp > 0 ? ` · OPP: ${opp}` : ''} · Progi: ${bumps}`}</span>
      </div>
    </button>
  );
}

function RouteAlternatives({ alternatives, activeId, onSelect }) {
  return (
    <>
      <div className="route-alts-title">Warianty trasy</div>
      <div className="route-alts-list">
        {alternatives.map((alt, idx) => (
          <RouteAlternativeCard
            key={idx}
            alt={alt}
            idx={idx}
            isActive={activeId ? alt.id === activeId : idx === 0}
            onSelect={onSelect}
          />
        ))}
      </div>
    </>
  );
}

export function clearRouteAlternativesCards(container) {
  if (!container) return;
  renderInto(container, null);
  container.hidden = true;
}

export function renderRouteAlternativesCards({ container, alternatives, activeId, onSelect }) {
  if (!container) return;
  const list = Array.isArray(alternatives) ? alternatives : [];
  if (list.length < 2) {
    clearRouteAlternativesCards(container);
    return;
  }
  container.hidden = false;
  renderInto(container, <RouteAlternatives alternatives={list} activeId={activeId} onSelect={onSelect} />);
}
