/** P5-7: the client only calls same-origin /api, so connect-src must stay 'self'. */
import * as fs from 'fs';
import * as path from 'path';

test('index.html CSP connect-src allows only self', () => {
  const html = fs.readFileSync(path.join(__dirname, '..', 'index.html'), 'utf8');
  const csp = /http-equiv="Content-Security-Policy"\s+content="([^"]+)"/.exec(html)?.[1] ?? '';
  const connect = csp.split(';').map(d => d.trim()).find(d => d.startsWith('connect-src'));
  expect(connect).toBe("connect-src 'self'");
});
