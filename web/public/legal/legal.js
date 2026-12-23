// Wstawia dane operatora z konfiguracji serwera (LEGAL_* w .env) do stron prawnych.
(function () {
  var cfg = window.NNAPER_CONFIG || {};
  var values = {
    name: cfg.LEGAL_OPERATOR_NAME,
    address: cfg.LEGAL_OPERATOR_ADDRESS,
    email: cfg.LEGAL_CONTACT_EMAIL,
    domain: window.location.host
  };
  document.querySelectorAll('[data-legal]').forEach(function (el) {
    var value = String(values[el.dataset.legal] || '').trim();
    if (value) el.textContent = value;
  });
})();
