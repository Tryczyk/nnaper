import maplibregl from 'maplibre-gl';
import { assignPointColor, createCirclePolygon, ROUTE_SEGMENT_COLORS } from './route-geometry.js';

function closestPointOnPolyline(coords, lng, lat) {
  if (!Array.isArray(coords) || coords.length === 0) return [lng, lat];
  if (coords.length === 1) return coords[0];
  const cosLat = Math.max(0.2, Math.cos((lat * Math.PI) / 180));
  let bestLon = coords[0][0];
  let bestLat = coords[0][1];
  let bestD2 = Infinity;

  for (let i = 0; i < coords.length - 1; i++) {
    const ax = coords[i][0] * cosLat;
    const ay = coords[i][1];
    const bx = coords[i + 1][0] * cosLat;
    const by = coords[i + 1][1];
    const px = lng * cosLat;
    const py = lat;
    const dx = bx - ax;
    const dy = by - ay;
    const len2 = dx * dx + dy * dy;
    let t = len2 > 1e-12 ? ((px - ax) * dx + (py - ay) * dy) / len2 : 0;
    if (t < 0) t = 0;
    else if (t > 1) t = 1;
    const qx = ax + t * dx;
    const qy = ay + t * dy;
    const d2 = (px - qx) * (px - qx) + (py - qy) * (py - qy);
    if (d2 < bestD2) {
      bestD2 = d2;
      bestLon = qx / cosLat;
      bestLat = qy;
    }
  }
  return [bestLon, bestLat];
}

export function createRouteMapLayerRenderer(
  map,
  {
    colorSeqRef,
    onMarkerDragEnd,
    onViaMarkerRemove,
    onPolylineDragInsert,
    isPickingAvoidPoint
  } = {}
) {
  let routeMarkers = [];
  let avoidMarkers = [];
  let activeSegmentCount = 0;
  let activeAltCount = 0;
  let altClickHandlers = [];
  let legInteractionHandlers = [];
  let hoverGhostMarker = null;
  let activePolylineDrag = null;

  function removeHoverGhost() {
    if (hoverGhostMarker) {
      try { hoverGhostMarker.remove(); } catch {}
      hoverGhostMarker = null;
    }
  }

  function clearDragPreviewLayer() {
    if (map.getLayer('inline-route-drag-preview-layer')) {
      try { map.removeLayer('inline-route-drag-preview-layer'); } catch {}
    }
    if (map.getSource('inline-route-drag-preview-src')) {
      try { map.removeSource('inline-route-drag-preview-src'); } catch {}
    }
  }

  function updateDragPreviewLine(startCoord, midCoord, endCoord) {
    const coords = [startCoord, midCoord, endCoord].filter((c) => Array.isArray(c) && c.length >= 2);
    if (coords.length < 2) return;
    const fc = {
      type: 'Feature',
      geometry: { type: 'LineString', coordinates: coords },
      properties: {}
    };
    const existing = map.getSource('inline-route-drag-preview-src');
    if (existing && typeof existing.setData === 'function') {
      existing.setData(fc);
    } else {
      map.addSource('inline-route-drag-preview-src', { type: 'geojson', data: fc });
      map.addLayer({
        id: 'inline-route-drag-preview-layer',
        type: 'line',
        source: 'inline-route-drag-preview-src',
        layout: { 'line-cap': 'round', 'line-join': 'round', 'line-sort-key': 100005 },
        paint: { 'line-color': '#38bdf8', 'line-width': 4, 'line-dasharray': [2, 1.5], 'line-opacity': 0.92 }
      });
    }
  }

  function ensureHoverGhostMarker(lngLat) {
    if (!hoverGhostMarker) {
      const el = document.createElement('div');
      el.className = 'inline-route-drag-ghost';
      el.title = 'Przeciągnij trasę, aby dociągnąć ją do innej drogi';
      hoverGhostMarker = new maplibregl.Marker({ element: el })
        .setLngLat(lngLat)
        .addTo(map);
    } else {
      hoverGhostMarker.setLngLat(lngLat);
    }
  }

  function detachLegInteractions() {
    legInteractionHandlers.forEach(({ event, layerId, fn }) => {
      try {
        if (layerId) map.off(event, layerId, fn);
        else map.off(event, fn);
      } catch {}
    });
    legInteractionHandlers = [];
    if (activePolylineDrag) {
      try { map.dragPan?.enable?.(); } catch {}
      activePolylineDrag = null;
    }
    removeHoverGhost();
    clearDragPreviewLayer();
  }

  function clearInlineRouteMarkers() {
    routeMarkers.forEach((m) => { try { m.remove(); } catch {} });
    routeMarkers = [];
  }

  function clearAlternativePolylines() {
    altClickHandlers.forEach(({ layerId, fn }) => {
      try { map.off('click', layerId, fn); } catch {}
    });
    altClickHandlers = [];
    for (let i = 0; i < activeAltCount; i++) {
      const layerId = `inline-planned-alt-${i}`;
      const sourceId = `inline-planned-alt-src-${i}`;
      if (map.getLayer(layerId)) map.removeLayer(layerId);
      if (map.getSource(sourceId)) map.removeSource(sourceId);
    }
    activeAltCount = 0;
  }

  function renderAlternativePolylines(alternatives, activeId, onSelectAlt) {
    clearAlternativePolylines();
    const list = (Array.isArray(alternatives) ? alternatives : []).filter((a, i) => {
      const id = a?.id || String(i);
      return id !== activeId && Array.isArray(a?.coordinates) && a.coordinates.length >= 2;
    });
    list.forEach((alt, idx) => {
      const sourceId = `inline-planned-alt-src-${idx}`;
      const layerId = `inline-planned-alt-${idx}`;
      map.addSource(sourceId, {
        type: 'geojson',
        data: { type: 'Feature', geometry: { type: 'LineString', coordinates: alt.coordinates }, properties: { altId: alt.id } }
      });
      map.addLayer({
        id: layerId,
        type: 'line',
        source: sourceId,
        layout: { 'line-cap': 'round', 'line-join': 'round', 'line-sort-key': 99990 },
        paint: { 'line-color': '#64748b', 'line-width': 4.5, 'line-opacity': 0.7, 'line-dasharray': [2, 1.5] }
      });
      if (onSelectAlt) {
        const fn = () => onSelectAlt(alt);
        map.on('click', layerId, fn);
        altClickHandlers.push({ layerId, fn });
      }
    });
    activeAltCount = list.length;
    bringInlineRouteLayersToFront();
  }

  function clearInlineRouteLayer() {
    detachLegInteractions();
    clearAlternativePolylines();
    for (let i = 0; i < activeSegmentCount; i++) {
      const hitId = `inline-planned-route-hit-${i}`;
      const layerId = `inline-planned-route-${i}`;
      const casingId = `inline-planned-route-casing-${i}`;
      const sourceId = `inline-planned-route-source-${i}`;
      if (map.getLayer(hitId)) map.removeLayer(hitId);
      if (map.getLayer(layerId)) map.removeLayer(layerId);
      if (map.getLayer(casingId)) map.removeLayer(casingId);
      if (map.getSource(sourceId)) map.removeSource(sourceId);
    }
    activeSegmentCount = 0;
  }

  function bringInlineRouteLayersToFront() {
    for (let i = 0; i < activeSegmentCount; i++) {
      const casingId = `inline-planned-route-casing-${i}`;
      const layerId = `inline-planned-route-${i}`;
      const hitId = `inline-planned-route-hit-${i}`;
      if (map.getLayer(casingId)) map.moveLayer(casingId);
      if (map.getLayer(layerId)) map.moveLayer(layerId);
      if (map.getLayer(hitId)) map.moveLayer(hitId);
    }
  }

  function attachPolylineDragHandlers(legIndex, hitId, legCoords) {
    if (!onPolylineDragInsert || !Array.isArray(legCoords) || legCoords.length < 2) return;

    const startCoord = legCoords[0];
    const endCoord = legCoords[legCoords.length - 1];

    const onMoveHover = (e) => {
      if (activePolylineDrag || isPickingAvoidPoint?.()) return;
      const snapped = closestPointOnPolyline(legCoords, e.lngLat.lng, e.lngLat.lat);
      ensureHoverGhostMarker(snapped);
      const canvas = map.getCanvas?.();
      if (canvas) canvas.style.cursor = 'grab';
    };

    const onLeaveHover = () => {
      if (activePolylineDrag) return;
      removeHoverGhost();
      const canvas = map.getCanvas?.();
      if (canvas) canvas.style.cursor = '';
    };

    const onMouseDown = (e) => {
      if (isPickingAvoidPoint?.()) return;
      if (e.originalEvent && e.originalEvent.button !== 0) return;
      e.preventDefault();

      const snapped = closestPointOnPolyline(legCoords, e.lngLat.lng, e.lngLat.lat);
      activePolylineDrag = {
        legIndex,
        startPointPx: { x: e.point.x, y: e.point.y },
        currentLngLat: snapped,
        moved: false
      };
      ensureHoverGhostMarker(snapped);
      try { map.dragPan?.disable?.(); } catch {}
      const canvas = map.getCanvas?.();
      if (canvas) canvas.style.cursor = 'grabbing';

      const onMapMove = (moveEvt) => {
        if (!activePolylineDrag) return;
        const dx = moveEvt.point.x - activePolylineDrag.startPointPx.x;
        const dy = moveEvt.point.y - activePolylineDrag.startPointPx.y;
        if (dx * dx + dy * dy >= 36) {
          activePolylineDrag.moved = true;
        }
        const cur = [moveEvt.lngLat.lng, moveEvt.lngLat.lat];
        activePolylineDrag.currentLngLat = cur;
        ensureHoverGhostMarker(cur);
        if (activePolylineDrag.moved) {
          updateDragPreviewLine(startCoord, cur, endCoord);
        }
      };

      const finishDrag = () => {
        map.off('mousemove', onMapMove);
        map.off('mouseup', finishDrag);
        const finished = activePolylineDrag;
        activePolylineDrag = null;
        try { map.dragPan?.enable?.(); } catch {}
        const c = map.getCanvas?.();
        if (c) c.style.cursor = '';
        clearDragPreviewLayer();
        removeHoverGhost();
        if (finished?.moved && Array.isArray(finished.currentLngLat)) {
          onPolylineDragInsert(legIndex, finished.currentLngLat[0], finished.currentLngLat[1]);
        }
      };

      map.on('mousemove', onMapMove);
      map.on('mouseup', finishDrag);
    };

    map.on('mousemove', hitId, onMoveHover);
    map.on('mouseleave', hitId, onLeaveHover);
    map.on('mousedown', hitId, onMouseDown);
    legInteractionHandlers.push(
      { event: 'mousemove', layerId: hitId, fn: onMoveHover },
      { event: 'mouseleave', layerId: hitId, fn: onLeaveHover },
      { event: 'mousedown', layerId: hitId, fn: onMouseDown }
    );
  }

  function renderCalculatedLegs(legs, shouldAutoGenerate, routePoints) {
    clearInlineRouteLayer();
    const segmentRoutes = [];
    legs.forEach((leg, index) => {
      const geom = leg.geometry || { type: 'LineString', coordinates: leg.coordinates };
      segmentRoutes.push({
        distance: leg.distance_m ?? leg.distance ?? 0,
        duration: leg.duration_s ?? leg.duration ?? 0,
        geometry: geom
      });
      const sourceId = `inline-planned-route-source-${index}`;
      const casingId = `inline-planned-route-casing-${index}`;
      const layerId = `inline-planned-route-${index}`;
      const hitId = `inline-planned-route-hit-${index}`;
      map.addSource(sourceId, { type: 'geojson', data: { type: 'Feature', geometry: geom, properties: {} } });
      map.addLayer({
        id: casingId,
        type: 'line',
        source: sourceId,
        layout: { 'line-cap': 'round', 'line-join': 'round', 'line-sort-key': 100000 },
        paint: { 'line-color': '#020617', 'line-width': 9, 'line-opacity': 0.85 }
      });
      map.addLayer({
        id: layerId,
        type: 'line',
        source: sourceId,
        layout: { 'line-cap': 'round', 'line-join': 'round', 'line-sort-key': 100001 },
        paint: {
          'line-color': shouldAutoGenerate
            ? '#0284c7'
            : (routePoints?.[index] ? assignPointColor(routePoints[index], null, null, colorSeqRef) : ROUTE_SEGMENT_COLORS[index % ROUTE_SEGMENT_COLORS.length]),
          'line-width': 5.5,
          'line-opacity': 1
        }
      });
      map.addLayer({
        id: hitId,
        type: 'line',
        source: sourceId,
        layout: { 'line-cap': 'round', 'line-join': 'round', 'line-sort-key': 100002 },
        paint: { 'line-color': '#ffffff', 'line-width': 20, 'line-opacity': 0 }
      });
      attachPolylineDragHandlers(index, hitId, geom.coordinates);
    });
    activeSegmentCount = legs.length;
    bringInlineRouteLayersToFront();
    return segmentRoutes;
  }

  function renderMapMarkersOnly(points) {
    clearInlineRouteMarkers();
    points.filter((p) => p?.place).forEach((point) => {
      const { place, type } = point;
      const color = assignPointColor(point, null, null, colorSeqRef);
      let marker;
      if (point.isVia && type === 'stop') {
        const viaEl = document.createElement('div');
        viaEl.className = 'inline-route-marker inline-route-via-marker';
        viaEl.style.borderColor = color || '#38bdf8';
        viaEl.title = 'Punkt kształtujący trasę — przeciągnij, aby zmienić drogę (dwuklik usuwa)';
        viaEl.addEventListener('dblclick', (e) => {
          e.stopPropagation();
          onViaMarkerRemove?.(point);
        });
        viaEl.addEventListener('contextmenu', (e) => {
          e.preventDefault();
          e.stopPropagation();
          onViaMarkerRemove?.(point);
        });
        marker = new maplibregl.Marker({ element: viaEl, draggable: true })
          .setLngLat([Number(place.lon), Number(place.lat)])
          .addTo(map);
      } else {
        marker = new maplibregl.Marker({ color, draggable: true })
          .setLngLat([Number(place.lon), Number(place.lat)])
          .addTo(map);
        const el = marker.getElement();
        el.classList.add('inline-route-marker', `inline-route-marker-${type}`);
        el.title = `${type === 'start' ? 'Start' : type === 'destination' ? 'Cel' : 'Punkt trasy'} — przeciągnij, aby przesunąć`;
      }

      marker.on('dragstart', () => removeHoverGhost());
      marker.on('dragend', () => {
        const ll = marker.getLngLat();
        point.place = {
          ...point.place,
          lon: ll.lng,
          lat: ll.lat,
          name: `${ll.lat.toFixed(5)}, ${ll.lng.toFixed(5)}`,
          display_name: `${ll.lat.toFixed(5)}, ${ll.lng.toFixed(5)}`
        };
        point._needsRoadSnap = true;
        onMarkerDragEnd?.(point);
      });

      routeMarkers.push(marker);
    });
  }

  function clearAvoidMarkersAndZones() {
    avoidMarkers.forEach((m) => { try { m.remove(); } catch {} });
    avoidMarkers = [];
    if (map.getLayer('inline-avoid-zones-fill')) map.removeLayer('inline-avoid-zones-fill');
    if (map.getLayer('inline-avoid-zones-line')) map.removeLayer('inline-avoid-zones-line');
    if (map.getSource('inline-avoid-zones-src')) map.removeSource('inline-avoid-zones-src');
  }

  function renderAvoidZonesOnMap(avoidPoints, onDragEnd) {
    clearAvoidMarkersAndZones();
    if (!avoidPoints.length) return;

    const features = avoidPoints.map((ap, idx) => ({
      type: 'Feature',
      geometry: { type: 'Polygon', coordinates: [createCirclePolygon(ap.lon, ap.lat, ap.radius_m || 300)] },
      properties: { idx }
    }));

    map.addSource('inline-avoid-zones-src', {
      type: 'geojson',
      data: { type: 'FeatureCollection', features }
    });
    map.addLayer({
      id: 'inline-avoid-zones-fill',
      type: 'fill',
      source: 'inline-avoid-zones-src',
      paint: { 'fill-color': '#ef4444', 'fill-opacity': 0.22 }
    });
    map.addLayer({
      id: 'inline-avoid-zones-line',
      type: 'line',
      source: 'inline-avoid-zones-src',
      paint: { 'line-color': '#ef4444', 'line-width': 2, 'line-dasharray': [2, 2] }
    });

    avoidPoints.forEach((ap, idx) => {
      const el = document.createElement('div');
      el.className = 'inline-avoid-marker';
      el.innerHTML = '<span class="inline-avoid-marker-bar"></span>';
      el.title = `Punkt unikania #${idx + 1} (promień ${ap.radius_m || 300}m) - przeciągnij aby przesunąć`;

      const marker = new maplibregl.Marker({ element: el, draggable: true })
        .setLngLat([ap.lon, ap.lat])
        .addTo(map);
      marker.on('dragend', () => {
        const ll = marker.getLngLat();
        ap.lon = ll.lng;
        ap.lat = ll.lat;
        renderAvoidZonesOnMap(avoidPoints, onDragEnd);
        onDragEnd?.();
      });
      avoidMarkers.push(marker);
    });
  }

  return {
    clearInlineRouteMarkers,
    clearInlineRouteLayer,
    clearAlternativePolylines,
    renderAlternativePolylines,
    bringInlineRouteLayersToFront,
    renderCalculatedLegs,
    renderMapMarkersOnly,
    clearAvoidMarkersAndZones,
    renderAvoidZonesOnMap,
    fitBoundsToCoords(coords, options = { padding: 90, maxZoom: 15 }) {
      if (!Array.isArray(coords) || coords.length === 0) return;
      try {
        const bounds = new maplibregl.LngLatBounds();
        coords.forEach((c) => bounds.extend([c.lon ?? c[0], c.lat ?? c[1]]));
        map.fitBounds(bounds, options);
      } catch {}
    }
  };
}
