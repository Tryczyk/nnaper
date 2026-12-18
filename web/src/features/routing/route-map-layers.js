import maplibregl from 'maplibre-gl';
import { assignPointColor, createCirclePolygon, ROUTE_SEGMENT_COLORS } from './route-geometry.js';

export function createRouteMapLayerRenderer(map, { colorSeqRef } = {}) {
  let routeMarkers = [];
  let avoidMarkers = [];
  let activeSegmentCount = 0;
  let activeAltCount = 0;
  let altClickHandlers = [];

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
    clearAlternativePolylines();
    for (let i = 0; i < activeSegmentCount; i++) {
      const layerId = `inline-planned-route-${i}`;
      const casingId = `inline-planned-route-casing-${i}`;
      const sourceId = `inline-planned-route-source-${i}`;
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
      if (map.getLayer(casingId)) map.moveLayer(casingId);
      if (map.getLayer(layerId)) map.moveLayer(layerId);
    }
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
      const marker = new maplibregl.Marker({ color })
        .setLngLat([Number(place.lon), Number(place.lat)])
        .addTo(map);
      const el = marker.getElement();
      el.classList.add('inline-route-marker', `inline-route-marker-${type}`);
      el.title = type === 'start' ? 'Start' : type === 'destination' ? 'Cel' : 'Punkt trasy';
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
