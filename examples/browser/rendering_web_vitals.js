import { browser } from 'k6/browser';
import { Trend } from 'k6/metrics';

// Compare browser_web_vital_lcp with the same Chromium build and viewport:
//   k6 run examples/browser/rendering_web_vitals.js
//   K6_BROWSER_ARGS=use-angle=swiftshader k6 run examples/browser/rendering_web_vitals.js
// Check the reported renderer. A headless browser may already be using SwiftShader.
// If both medians shift together, Chromium itself is reporting a different paint time.
const observedLCP = new Trend('observed_lcp', true);

export const options = {
  scenarios: {
    ui: {
      executor: 'shared-iterations',
      iterations: 5,
      options: { browser: { type: 'chromium' } },
    },
  },
  thresholds: { browser_web_vital_lcp: ['min>0'] },
};

export default async function () {
  const page = await browser.newPage({ viewport: { width: 1280, height: 720 } });
  const url = 'https://rendering.test/';

  try {
    // Serve the same page locally so network latency doesn't affect the comparison.
    await page.route(url, async (route) => {
      await route.fulfill({
        contentType: 'text/html',
        body: `<!doctype html>
          <link rel="icon" href="data:,">
          <canvas width="1024" height="512"></canvas>`,
      });
    });
    await page.goto(url);

    const renderer = await page.evaluate(() => {
      const gl = document.querySelector('canvas').getContext('webgl2');
      if (!gl) {
        throw new Error('WebGL 2 is unavailable in this browser');
      }
      const info = gl.getExtension('WEBGL_debug_renderer_info');

      // Draw overlapping rectangles before displaying the only LCP candidate.
      gl.enable(gl.SCISSOR_TEST);
      for (let i = 0; i < 512; i++) {
        gl.scissor(i, i % 256, 512, 256);
        gl.clearColor(i / 512, 0.5, 1 - i / 512, 1);
        gl.clear(gl.COLOR_BUFFER_BIT);
      }

      // A synchronous read makes the page wait for the queued drawing commands.
      gl.readPixels(512, 256, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, new Uint8Array(4));
      if (gl.isContextLost()) {
        throw new Error('WebGL context lost during rendering');
      }

      const observer = new PerformanceObserver((list) => {
        observer.disconnect();
        window.observedLCP = list.getEntries()[0].startTime;
      });
      observer.observe({ type: 'largest-contentful-paint', buffered: true });

      const heading = document.createElement('h1');
      heading.textContent = 'Rendering complete';
      document.body.append(heading);

      return gl.getParameter(info ? info.UNMASKED_RENDERER_WEBGL : gl.RENDERER);
    });
    console.log('WebGL renderer:', renderer);

    // Wait for the browser to deliver LCP before closing the page.
    await page.waitForFunction(() => window.observedLCP > 0, { timeout: 10000 });
    observedLCP.add(await page.evaluate(() => window.observedLCP));
  } finally {
    await page.close();
  }
}
