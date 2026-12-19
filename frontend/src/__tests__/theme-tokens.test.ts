/**
 * Dark palette tokens (issue #699): key coverage, WCAG contrast, inertness.
 */
import fs from 'fs';
import path from 'path';

const STYLES = path.join(__dirname, '..', 'styles');
const baseCss = fs.readFileSync(path.join(STYLES, 'base.css'), 'utf8');

/** Colour tokens that keep their :root value in the dark scheme on purpose. */
const UNTHEMED = new Set([
  '--cudly-brand-aws', '--cudly-brand-aws-fg', '--cudly-brand-azure', '--cudly-brand-gcp', '--cudly-white', // brand marks
  '--cudly-mask-opaque', '--cudly-scroll-hint-ink', // alpha-only masks
  '--cudly-shadow-ink-08', '--cudly-shadow-ink-10', '--cudly-shadow-ink-13', '--cudly-shadow-ink-15',
  '--cudly-shadow-ink-18', '--cudly-shadow-ink-20', '--cudly-shadow-ink-40', '--cudly-shadow-scroll',
  '--cudly-scrim', '--cudly-shadow-dialog', // black-ish inks work on both schemes
]);

function declarations(body: string): Map<string, string> {
  const out = new Map<string, string>();
  for (const m of body.matchAll(/(--cudly-[\w-]+)\s*:\s*([^;]+);/g)) out.set(m[1]!, m[2]!.trim());
  return out;
}

const rootBody = /^:root\s*\{([\s\S]*?)\n\}/m.exec(baseCss)![1]!;
const darkBody = /^:root\[data-theme="dark"\]\s*\{([\s\S]*?)\n\}/m.exec(baseCss)![1]!;
const mediaDarkBody = /@media\s*\(prefers-color-scheme:\s*dark\)\s*\{\s*:root:not\(\[data-theme="light"\]\)\s*\{([\s\S]*?)\n\s*\}\n\}/m.exec(baseCss)![1]!;
const light = declarations(rootBody);
const dark = declarations(darkBody);
const mediaDark = declarations(mediaDarkBody);
const isColour = (v: string): boolean => /#[0-9a-f]{3,8}\b|\brgba?\(/i.test(v);

function luminance(hex: string): number {
  const h = hex.length === 4 ? [...hex.slice(1)].map((c) => c + c).join('') : hex.slice(1);
  const [r, g, b] = [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255)
    .map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
}

const PAIRS: ReadonlyArray<readonly [string, string]> = [
  ['--cudly-text', '--cudly-surface'], ['--cudly-text', '--cudly-bg'],
  ['--cudly-text-muted', '--cudly-surface'], ['--cudly-text-subtle', '--cudly-surface'],
  ['--cudly-primary-fg', '--cudly-primary'], ['--cudly-primary', '--cudly-surface'],
  ['--cudly-error-fg', '--cudly-error-bg'], ['--cudly-success-fg', '--cudly-success-bg'], ['--cudly-savings-total-fg', '--cudly-success-bg'],
  ['--cudly-warn-fg', '--cudly-warn-bg'],
  ['--cudly-on-solid', '--cudly-primary'], ['--cudly-on-solid', '--cudly-primary-hover'],
  ['--cudly-on-solid', '--cudly-success'], ['--cudly-on-solid', '--cudly-error'],
  ['--cudly-on-solid', '--cudly-error-fg'],
  // Links, neutral and info badges, table rows and hovers, chart axis text, tinted accents
  ['--cudly-link', '--cudly-surface'], ['--cudly-link-hover', '--cudly-surface'],
  ['--cudly-text-muted', '--cudly-border'], ['--cudly-primary', '--cudly-info-bg'],
  ['--cudly-text', '--cudly-surface-faint'], ['--cudly-text', '--cudly-surface-subtle'],
  ['--cudly-text', '--cudly-surface-hover'], ['--cudly-text', '--cudly-surface-header'],
  ['--cudly-accent-fg', '--cudly-surface-tint'],
  ['--cudly-chart-text', '--cudly-surface'], ['--cudly-chart-text', '--cudly-bg'],
];

/** Non-text contrast (WCAG 1.4.11): control borders against the surface they sit on. */
const BORDER_PAIRS: ReadonlyArray<readonly [string, string]> = [
  ['--cudly-border-strong', '--cudly-surface'],
  ['--cudly-border-strong', '--cudly-surface-header'],
  ['--cudly-border-strong', '--cudly-surface-subtle'],
];

describe('dark palette tokens', () => {
  it('overrides every colour token except the documented unthemed ones', () => {
    const colourTokens = [...light].filter(([, v]) => isColour(v)).map(([k]) => k);
    const missing = colourTokens.filter((k) => !dark.has(k) && !UNTHEMED.has(k));
    expect(missing).toEqual([]);
  });

  it('defines no token that :root lacks, and none of the unthemed ones', () => {
    expect([...dark.keys()].filter((k) => !light.has(k))).toEqual([]);
    expect([...dark.keys()].filter((k) => UNTHEMED.has(k))).toEqual([]);
    expect([...UNTHEMED].filter((k) => !light.has(k))).toEqual([]);
  });

  it('never repeats the light value (a no-op override hides a missing design choice)', () => {
    expect([...dark].filter(([k, v]) => light.get(k) === v).map(([k]) => k)).toEqual([]);
  });

  it.each(PAIRS)('%s on %s reaches WCAG AA 4.5:1 in both schemes', (fg, bg) => {
    for (const [name, tokens] of [['light', light], ['dark', new Map([...light, ...dark])]] as const) {
      const ratio = contrast(tokens.get(fg)!, tokens.get(bg)!);
      expect([name, fg, bg, ratio >= 4.5]).toEqual([name, fg, bg, true]);
    }
  });

  it.each(BORDER_PAIRS)('%s on %s reaches the 3:1 non-text minimum in dark', (fg, bg) => {
    const tokens = new Map([...light, ...dark]);
    expect(contrast(tokens.get(fg)!, tokens.get(bg)!)).toBeGreaterThanOrEqual(3);
  });

  it('reaches dark contrast targets for text-subtle on border/neutral-hover and on-primary-50 on primary', () => {
    expect(contrast(dark.get('--cudly-text-subtle')!, dark.get('--cudly-border')!)).toBeGreaterThanOrEqual(4.5);
    expect(contrast(dark.get('--cudly-text-subtle')!, dark.get('--cudly-neutral-hover-bg')!)).toBeGreaterThanOrEqual(4.5);
    const m = /^rgba\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*([0-9.]+)\s*\)$/.exec(dark.get('--cudly-on-primary-50')!)!;
    const alpha = parseFloat(m[4]!);
    const bgHex = dark.get('--cudly-primary')!.slice(1);
    const blend = [1, 2, 3].map((idx, i) => {
      const fgC = parseInt(m[idx]!, 10);
      const bgC = parseInt(bgHex.slice(i * 2, i * 2 + 2), 16);
      return Math.round(alpha * fgC + (1 - alpha) * bgC).toString(16).padStart(2, '0');
    }).join('');
    expect(contrast(`#${blend}`, dark.get('--cudly-primary')!)).toBeGreaterThanOrEqual(3);
  });

  it('keeps the prefers-color-scheme dark block identical to data-theme="dark"', () => {
    expect(mediaDarkBody).toMatch(/color-scheme:\s*dark;/);
    expect(mediaDark).toEqual(dark);
  });

  it('leaves no literal white in any stylesheet (use a token)', () => {
    const sheets = fs.readdirSync(STYLES).filter((f) => f.endsWith('.css'));
    // Token definitions (--name: value;) are where white may live; every other declaration must use a token.
    const literal = /(?<![\w-])white(?![\w-])|#f{3}\b|#f{6}\b/i;
    const hits = sheets.filter((f) => literal.test(
      fs.readFileSync(path.join(STYLES, f), 'utf8')
        .replace(/\/\*[\s\S]*?\*\//g, '')
        .replace(/--[\w-]+:\s*[^;]+;/g, '')));
    expect(hits).toEqual([]);
  });

  it('declares color-scheme for both schemes', () => {
    expect(rootBody).toMatch(/color-scheme:\s*light;/);
    expect(darkBody).toMatch(/color-scheme:\s*dark;/);
  });

  it('applies dark only via data-theme="dark" or the OS preference unless data-theme="light"', () => {
    // Every rule that sets a themed token must be the base :root, :root[data-theme="dark"], or :root:not([data-theme="light"]).
    const sheets = fs.readdirSync(STYLES).filter((f) => f.endsWith('.css'))
      .map((f) => fs.readFileSync(path.join(STYLES, f), 'utf8')).join('\n')
      .replace(/\/\*[\s\S]*?\*\//g, '');
    expect(sheets.match(/prefers-color-scheme/g)).toHaveLength(1);
    const themed = [...dark.keys()];
    const rules = [...sheets.matchAll(/([^{}]+)\{([^{}]*)\}/g)];
    const offenders = rules
      .filter(([, , body]) => themed.some((k) => new RegExp(`(^|[\\s;])${k}\\s*:`).test(body!)))
      .map(([, sel]) => sel!.trim())
      .filter((sel) => sel !== ':root' && !/^:root\[data-theme="dark"\]$/.test(sel) && sel !== ':root:not([data-theme="light"])');
    expect(offenders).toEqual([]);
  });

  it('the purchase modal savings total uses the contrast-checked token', () => {
    const css = fs.readFileSync(path.join(STYLES, 'modals-review.css'), 'utf8');
    expect(css).toMatch(/\.fanout-total\.fanout-total-savings strong\s*\{[^}]*color:\s*var\(--cudly-savings-total-fg\)/);
  });
});
