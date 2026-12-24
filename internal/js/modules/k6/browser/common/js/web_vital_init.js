function print(metric) {
  const m = {
    id: metric.id,
    name: metric.name,
    value: metric.value,
    rating: metric.rating,
    delta: metric.delta,
    numEntries: metric.entries.length,
    navigationType: metric.navigationType,
    url: window.location.href,
    // To be able to associate a Web Vital measurement to the PageNavigation
    // span, we need to collect the span ID that was previously set in the
    // page after the navigation, and pass it back to k6 browser included in
    // the WV event so the measurement can be correctly linked to the page
    // navigation span
    spanID: window.k6SpanId,
  }
  window.k6browserSendWebVitalMetric(JSON.stringify(m))
}

function load() {
  // Only report Web Vitals for the top-level document; embedded iframes (including
  // src-less "friendly" iframes written via document.open/write whose location.href
  // matches the parent page) have their own timeOrigin and would overwrite the
  // parent page's FCP/LCP samples.
  if (window !== window.top) {
    return;
  }

  webVitals.onCLS(print, {reportAllChanges: true});
  webVitals.onLCP(print, {reportAllChanges: true});

  webVitals.onFCP(print, {reportAllChanges: true});
  webVitals.onINP(print, {reportAllChanges: true});
  webVitals.onTTFB(print, {reportAllChanges: true});
}

load();
