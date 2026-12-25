import { useEffect, useRef, useState } from 'react';
import {
  buildRecursiveLayerTree,
  collectLeafIds,
  fetchLayersCatalog,
  queryViewportSubclasses
} from './layerTreeData.js';

function IndeterminateCheckbox({ checked, indeterminate, onChange, ariaLabel }) {
  const ref = useRef(null);
  useEffect(() => {
    if (ref.current) ref.current.indeterminate = Boolean(indeterminate);
  }, [indeterminate]);
  return (
    <input
      ref={ref}
      type="checkbox"
      checked={Boolean(checked)}
      aria-label={ariaLabel}
      onChange={(e) => onChange(e.target.checked)}
    />
  );
}

function TreeBranch({ branch, expandedMap, onToggleExpand, onToggleBranch, onToggleLeaf, onStyleLeaf }) {
  const isExpanded = Boolean(expandedMap[branch.key]);
  return (
    <div
      className="tree-node"
      data-group-name={branch.depth === 1 ? branch.label : undefined}
      style={{ marginLeft: branch.depth > 1 ? '10px' : '0' }}
    >
      <div className="node-header" onClick={() => onToggleExpand(branch.key)}>
        <span className="node-toggle-arrow" aria-hidden="true">{isExpanded ? '▾' : '▸'}</span>
        <span onClick={(e) => e.stopPropagation()}>
          <IndeterminateCheckbox
            checked={branch.allChecked}
            indeterminate={branch.indeterminate}
            ariaLabel={`Przełącz grupę ${branch.label}`}
            onChange={(checked) => onToggleBranch(branch, checked)}
          />
        </span>
        <span className="node-title" title={branch.key}>
          {branch.label}
        </span>
        <span className="node-count-badge" style={{ marginLeft: 'auto', fontSize: '11px', color: '#94a3b8' }}>
          {`${branch.activeCount}/${branch.totalCount}`}
        </span>
      </div>
      {isExpanded && (
        <div className="node-children">
          {branch.branches.map((sub) => (
            <TreeBranch
              key={sub.key}
              branch={sub}
              expandedMap={expandedMap}
              onToggleExpand={onToggleExpand}
              onToggleBranch={onToggleBranch}
              onToggleLeaf={onToggleLeaf}
              onStyleLeaf={onStyleLeaf}
            />
          ))}
          {branch.leaves.map((leaf) => (
            <div key={leaf.id} className="leaf-container" data-layer-id={leaf.id}>
              <label className="leaf-left" title={leaf.id}>
                <input
                  type="checkbox"
                  checked={leaf.checked}
                  onChange={(e) => onToggleLeaf(leaf.id, e.target.checked)}
                />
                <span>{leaf.label}</span>
              </label>
              {onStyleLeaf && (
                <button
                  type="button"
                  className="leaf-style-btn"
                  title={`Stylizuj: ${leaf.label}`}
                  onClick={() => onStyleLeaf(leaf.id)}
                >
                  🎨
                </button>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export function LayerTreeTab({
  map,
  layerItems,
  groupOrder,
  isLayerChecked,
  onToggleLayer,
  onToggleBranch,
  onStyleLeaf
}) {
  const [, setTick] = useState(0);
  const [expandedMap, setExpandedMap] = useState({});
  const [catalog, setCatalog] = useState(null);
  const [viewportItems, setViewportItems] = useState(null);

  useEffect(() => {
    let alive = true;
    fetchLayersCatalog().then((data) => {
      if (alive && data?.ready) setCatalog(data);
    });
    return () => { alive = false; };
  }, []);

  const branches = buildRecursiveLayerTree(layerItems, isLayerChecked, groupOrder);

  const handleToggleExpand = (key) => {
    setExpandedMap((prev) => ({ ...prev, [key]: !prev[key] }));
  };

  const handleToggleLeaf = (layerId, checked) => {
    onToggleLayer(layerId, checked);
    setTick((t) => t + 1);
  };

  const handleToggleBranch = (branch, checked) => {
    const ids = collectLeafIds(branch);
    onToggleBranch(branch, ids, checked);
    setTick((t) => t + 1);
  };

  const handleViewportDrilldown = () => {
    setViewportItems(queryViewportSubclasses(map));
  };

  return (
    <div className="recursive-layer-tree">
      {branches.map((branch) => (
        <TreeBranch
          key={branch.key}
          branch={branch}
          expandedMap={expandedMap}
          onToggleExpand={handleToggleExpand}
          onToggleBranch={handleToggleBranch}
          onToggleLeaf={handleToggleLeaf}
          onStyleLeaf={onStyleLeaf}
        />
      ))}

      <div style={{ marginTop: '10px', paddingTop: '8px', borderTop: '1px solid #1e293b' }}>
        <button
          type="button"
          id="btn-viewport-drilldown"
          className="settings-mini-btn"
          style={{ width: '100%' }}
          onClick={handleViewportDrilldown}
        >
          Rozbij z widocznych kafelków
        </button>
        {catalog?.ready && (
          <div style={{ fontSize: '11px', color: '#94a3b8', marginTop: '6px' }}>
            {`Katalog OSM: ${catalog.pois?.length || 0} klas POI · ${catalog.infrastructure?.length || 0} infra · ${catalog.highways?.length || 0} dróg`}
          </div>
        )}
        {Array.isArray(viewportItems) && (
          <div id="viewport-drilldown-results" style={{ marginTop: '6px', fontSize: '11px', color: '#cbd5e1', maxHeight: '140px', overflowY: 'auto' }}>
            {viewportItems.length === 0
              ? 'Brak widocznych obiektów wektorowych w tym widoku.'
              : viewportItems.map((it) => (
                <div key={`${it.layer}:${it.subclass}`} style={{ display: 'flex', justifyContent: 'space-between', padding: '2px 0' }}>
                  <span>{`${it.layer} / ${it.subclass}`}</span>
                  <strong>{it.count}</strong>
                </div>
              ))}
          </div>
        )}
      </div>
    </div>
  );
}
