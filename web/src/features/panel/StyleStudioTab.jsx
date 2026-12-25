import { useMemo, useState } from 'react';
import { resetLayerStyle, savedLayerStyle } from '../../map/basemap-state.js';
import {
  applySavedStyleToLayer,
  getStoredConfig,
  saveStoredConfig,
  updateLayerProperty
} from '../../map/layer-config.js';
import { buildStyleCatalog } from './styleLayerCatalog.js';

export function StyleStudioTab({ map, initialLayerId }) {
  const [query, setQuery] = useState('');
  const [selectedId, setSelectedId] = useState(initialLayerId || 'nnaper-fog-fill-layer');
  const [, setTick] = useState(0);

  const catalog = useMemo(() => buildStyleCatalog(map), [map]);
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return catalog;
    return catalog.filter((it) => it.label.toLowerCase().includes(q) || it.group.toLowerCase().includes(q) || it.id.toLowerCase().includes(q));
  }, [catalog, query]);

  const current = catalog.find((c) => c.id === selectedId) || catalog[0] || null;
  const cfg = getStoredConfig();
  const saved = (current && savedLayerStyle(cfg.layers?.[current.id], current.id)) || {};

  const applyPatch = (patch) => {
    if (!current) return;
    updateLayerProperty(current.id, patch);
    applySavedStyleToLayer(map, current.id);
    setTick((t) => t + 1);
  };

  const resetCurrent = () => {
    if (!current) return;
    const next = getStoredConfig();
    if (next.layers && next.layers[current.id]) {
      const rest = resetLayerStyle(next.layers[current.id], current.id);
      if (rest) next.layers[current.id] = rest;
      else delete next.layers[current.id];
      saveStoredConfig(next);
    }
    setTick((t) => t + 1);
  };

  return (
    <div id="studio-react-root" style={{ display: 'flex', flexDirection: 'column', gap: '10px', marginTop: '8px' }}>
      <input
        type="search"
        id="studio-layer-search"
        className="settings-dark-input"
        placeholder="Szukaj warstwy (np. Samoloty, Mgła, Heatmapa, Autostrady)..."
        value={query}
        onChange={(e) => setQuery(e.target.value)}
      />

      <div
        id="studio-layer-list"
        style={{ maxHeight: '170px', overflowY: 'auto', border: '1px solid #1e293b', borderRadius: '6px', background: '#090d16' }}
      >
        {filtered.map((item) => {
          const active = item.id === current?.id;
          const swatch = savedLayerStyle(cfg.layers?.[item.id], item.id)?.color || item.defaultColor;
          return (
            <button
              key={item.id}
              type="button"
              data-layer-id={item.id}
              onClick={() => setSelectedId(item.id)}
              style={{
                width: '100%',
                display: 'flex',
                alignItems: 'center',
                gap: '8px',
                padding: '6px 8px',
                border: 'none',
                borderBottom: '1px solid #1e293b',
                background: active ? 'rgba(2, 132, 199, 0.25)' : 'transparent',
                color: active ? '#ffffff' : '#cbd5e1',
                fontSize: '12px',
                textAlign: 'left',
                cursor: 'pointer'
              }}
            >
              <span style={{ width: '10px', height: '10px', borderRadius: '999px', background: swatch, flexShrink: 0 }} />
              <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{item.label}</span>
              <span style={{ fontSize: '10px', color: item.activeOnMap ? '#4ade80' : '#64748b' }}>
                {item.activeOnMap ? item.type : 'wył.'}
              </span>
            </button>
          );
        })}
      </div>

      {current && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '8px', padding: '8px', border: '1px solid #1e293b', borderRadius: '6px', background: '#0f172a' }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontSize: '12px', fontWeight: 700, color: '#38bdf8' }}>
            <span>{current.label}</span>
            <button type="button" id="btn-studio-reset-layer" className="settings-mini-btn" onClick={resetCurrent}>Resetuj</button>
          </div>

          {current.dataDriven && (
            <label className="settings-checkbox-row" style={{ marginBottom: 0 }}>
              <input
                type="checkbox"
                checked={Boolean(saved.overrideDataDriven)}
                onChange={(e) => applyPatch({ overrideDataDriven: e.target.checked })}
              />
              <span>Nadpisz kolory dynamiczne jednolitym kolorem</span>
            </label>
          )}

          {current.type !== 'raster' && (!current.dataDriven || saved.overrideDataDriven) && (
            <label style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: '12px', color: '#cbd5e1' }}>
              <span>Kolor</span>
              <input
                type="color"
                value={saved.color || current.defaultColor}
                onChange={(e) => applyPatch({ color: e.target.value })}
              />
            </label>
          )}

          <label style={{ display: 'flex', flexDirection: 'column', gap: '2px', fontSize: '12px', color: '#cbd5e1' }}>
            <span>{`Przezroczystość: ${Math.round((saved.opacity ?? 1) * 100)}%`}</span>
            <input
              type="range"
              min="0.1"
              max="1"
              step="0.05"
              value={saved.opacity ?? 1}
              onChange={(e) => applyPatch({ opacity: Number(e.target.value) })}
            />
          </label>

          {current.type === 'symbol' && (
            <label style={{ display: 'flex', flexDirection: 'column', gap: '2px', fontSize: '12px', color: '#cbd5e1' }}>
              <span>{`Rozmiar ikony: ${(saved.iconSize ?? 1).toFixed(2)}x`}</span>
              <input
                type="range"
                min="0.4"
                max="2.0"
                step="0.05"
                value={saved.iconSize ?? 1}
                onChange={(e) => applyPatch({ iconSize: Number(e.target.value) })}
              />
            </label>
          )}

          {current.type === 'raster' && (
            <>
              <label style={{ display: 'flex', flexDirection: 'column', gap: '2px', fontSize: '12px', color: '#cbd5e1' }}>
                <span>{`Kontrast: ${(saved.rasterContrast ?? 0).toFixed(2)}`}</span>
                <input
                  type="range"
                  min="-0.5"
                  max="0.8"
                  step="0.05"
                  value={saved.rasterContrast ?? 0}
                  onChange={(e) => applyPatch({ rasterContrast: Number(e.target.value) })}
                />
              </label>
              <label style={{ display: 'flex', flexDirection: 'column', gap: '2px', fontSize: '12px', color: '#cbd5e1' }}>
                <span>{`Nasycenie: ${(saved.rasterSaturation ?? 0).toFixed(2)}`}</span>
                <input
                  type="range"
                  min="-1"
                  max="1"
                  step="0.05"
                  value={saved.rasterSaturation ?? 0}
                  onChange={(e) => applyPatch({ rasterSaturation: Number(e.target.value) })}
                />
              </label>
            </>
          )}
        </div>
      )}
    </div>
  );
}
