import { apiJson } from '../../core/api.js';

/**
 * Builds an arbitrary-depth recursive tree from MapLibre layer IDs separated by "/".
 * Computes activeCount, totalCount and indeterminate flags bottom-up.
 */
export function buildRecursiveLayerTree(layerItems, isCheckedFn, groupOrder = []) {
  const root = { key: '__root__', label: '', children: new Map(), leaves: [] };

  for (const item of layerItems) {
    const parts = item.id.split('/').map((p) => p.trim()).filter(Boolean);
    if (!parts.length) continue;
    const leafLabel = parts[parts.length - 1];
    const branchParts = parts.length > 1 ? parts.slice(0, -1) : ['Inne'];

    let cursor = root;
    let pathAcc = '';
    for (const seg of branchParts) {
      pathAcc = pathAcc ? `${pathAcc}/${seg}` : seg;
      if (!cursor.children.has(seg)) {
        cursor.children.set(seg, {
          key: pathAcc,
          label: seg,
          children: new Map(),
          leaves: []
        });
      }
      cursor = cursor.children.get(seg);
    }
    cursor.leaves.push({
      id: item.id,
      label: leafLabel,
      checked: Boolean(isCheckedFn(item.id))
    });
  }

  const finalize = (node, depth) => {
    const childBranches = Array.from(node.children.values()).map((c) => finalize(c, depth + 1));
    if (depth === 0) {
      const prio = (n) => (n.label === 'GPS' ? 1 : 10);
      const orderIdx = (n) => {
        const idx = groupOrder.indexOf(n.label);
        return idx === -1 ? 9999 : idx;
      };
      childBranches.sort((a, b) => {
        const oa = orderIdx(a);
        const ob = orderIdx(b);
        if (oa !== ob) return oa - ob;
        const pa = prio(a);
        const pb = prio(b);
        if (pa !== pb) return pa - pb;
        return a.label.localeCompare(b.label, 'pl');
      });
    } else {
      childBranches.sort((a, b) => a.label.localeCompare(b.label, 'pl'));
    }

    let totalCount = node.leaves.length;
    let activeCount = node.leaves.filter((l) => l.checked).length;
    for (const cb of childBranches) {
      totalCount += cb.totalCount;
      activeCount += cb.activeCount;
    }

    return {
      key: node.key,
      label: node.label,
      depth,
      branches: childBranches,
      leaves: node.leaves,
      totalCount,
      activeCount,
      allChecked: totalCount > 0 && activeCount === totalCount,
      indeterminate: activeCount > 0 && activeCount < totalCount
    };
  };

  return finalize(root, 0).branches;
}

export function collectLeafIds(branch) {
  const ids = branch.leaves.map((l) => l.id);
  for (const child of branch.branches) {
    ids.push(...collectLeafIds(child));
  }
  return ids;
}

export async function fetchLayersCatalog() {
  try {
    return await apiJson('/api/osm/layers-catalog', { method: 'GET', skipAuthEvent: true });
  } catch {
    return null;
  }
}

export function queryViewportSubclasses(map) {
  if (!map || typeof map.querySourceFeatures !== 'function') return [];
  const counts = new Map();
  const sourcesToScan = [
    ['osm-pois-source', 'osm-pois', 'subclass'],
    ['basemap-tiles', 'poi', 'class'],
    ['basemap-tiles', 'transportation', 'class']
  ];
  for (const [srcId, srcLayer, prop] of sourcesToScan) {
    if (!map.getSource?.(srcId)) continue;
    try {
      const feats = map.querySourceFeatures(srcId, { sourceLayer: srcLayer }) || [];
      for (const f of feats) {
        const val = f?.properties?.[prop];
        if (!val) continue;
        const key = `${srcLayer}:${val}`;
        counts.set(key, (counts.get(key) || 0) + 1);
      }
    } catch {
      // Ignore sources not yet loaded
    }
  }
  return Array.from(counts.entries())
    .map(([key, count]) => {
      const [layer, subclass] = key.split(':');
      return { layer, subclass, count };
    })
    .sort((a, b) => b.count - a.count)
    .slice(0, 30);
}
