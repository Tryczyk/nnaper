import maplibregl from 'maplibre-gl';

export function createGeolocationController(map) {
  let userLocationMarker = null;
  let userLocationWatchId = null;

  function updateUserLocationOnMap(lat, lon, accuracy = 25, fly = true) {
    if (!map) return;

    if (!userLocationMarker) {
      const el = document.createElement('div');
      el.className = 'nnaper-user-location-dot';
      el.title = 'Twoja aktualna lokalizacja GPS';
      userLocationMarker = new maplibregl.Marker({ element: el })
        .setLngLat([lon, lat])
        .addTo(map);
    } else {
      userLocationMarker.setLngLat([lon, lat]);
    }

    if (!map.getSource('user-location-accuracy-source')) {
      map.addSource('user-location-accuracy-source', {
        type: 'geojson',
        data: { type: 'FeatureCollection', features: [] }
      });
      map.addLayer({
        id: 'user-location-accuracy-layer',
        type: 'circle',
        source: 'user-location-accuracy-source',
        paint: {
          'circle-radius': 24,
          'circle-color': 'rgba(56, 189, 248, 0.18)',
          'circle-stroke-width': 1.5,
          'circle-stroke-color': '#38bdf8'
        }
      });
    }

    const accSrc = map.getSource('user-location-accuracy-source');
    if (accSrc) {
      accSrc.setData({
        type: 'FeatureCollection',
        features: [{
          type: 'Feature',
          geometry: { type: 'Point', coordinates: [lon, lat] },
          properties: { accuracy }
        }]
      });
    }

    if (fly) {
      map.flyTo({ center: [lon, lat], zoom: Math.max(map.getZoom(), 15), duration: 1000 });
    }
  }

  function stopWatch() {
    if (userLocationWatchId !== null && typeof navigator !== 'undefined' && navigator.geolocation) {
      navigator.geolocation.clearWatch(userLocationWatchId);
      userLocationWatchId = null;
    }
  }

  function locateUserOnMap(callback) {
    if (typeof navigator === 'undefined' || !navigator.geolocation) {
      window.alert('Twoja przeglądarka nie obsługuje usługi lokalizacji.');
      if (typeof callback === 'function') callback(null);
      return;
    }

    navigator.geolocation.getCurrentPosition(
      (pos) => {
        const { latitude, longitude, accuracy } = pos.coords;
        updateUserLocationOnMap(latitude, longitude, accuracy || 20, true);
        if (typeof callback === 'function') callback({ lat: latitude, lon: longitude, accuracy });

        if (userLocationWatchId === null) {
          userLocationWatchId = navigator.geolocation.watchPosition(
            (watchPos) => {
              updateUserLocationOnMap(
                watchPos.coords.latitude,
                watchPos.coords.longitude,
                watchPos.coords.accuracy || 20,
                false
              );
            },
            () => {},
            { enableHighAccuracy: true, maximumAge: 10000 }
          );
        }
      },
      (err) => {
        let msg = 'Nie udało się ustalić Twojej lokalizacji.';
        if (err.code === 1) msg = 'Dostęp do lokalizacji jest zablokowany. Zezwól na dostęp w przeglądarce.';
        else if (err.code === 2) msg = 'Nie można ustalić aktualnej pozycji urządzenia.';
        else if (err.code === 3) msg = 'Przekroczono czas oczekiwania na ustalenie pozycji.';
        window.alert(msg);
        if (typeof callback === 'function') callback(null);
      },
      { enableHighAccuracy: true, timeout: 8000, maximumAge: 5000 }
    );
  }

  if (typeof window !== 'undefined') {
    window.addEventListener('pagehide', stopWatch);
  }

  return { locateUserOnMap, stopWatch };
}
