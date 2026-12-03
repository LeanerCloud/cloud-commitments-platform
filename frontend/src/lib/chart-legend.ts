/**
 * Keyboard-accessible legend for a Chart.js 4 chart. Callers turn Chart.js's
 * canvas legend off and mount this one: each series is a real <button
 * aria-pressed>, so Enter/Space toggle it.
 *
 * Contract: the handle owns the hidden labels (seeded from the chart, then
 * from readHidden(storageKey), persisted when storageKey is set). Chart.js ties
 * visibility to the dataset object, and upsertChart swaps those, so call
 * refresh(chart) after every upsertChart: it rebinds to the (possibly new)
 * chart, re-applies the hidden labels and re-renders the chips (mount does
 * the same, so stored labels apply even if a caller skipped readHidden). Series are
 * keyed by label (same-label datasets share state; empty labels get no chip);
 * dataset legends only (pie/doughnut data-item visibility is unsupported).
 * A non-string swatch color (gradient, scriptable) falls back to --cudly-chart-1.
 */
import type { Chart } from 'chart.js';

export interface ChartLegendOptions {
  label: string;
  storageKey?: string;
  labels?: string[];
  /** Called after each user toggle with a copy of the hidden labels; a throwing callback never breaks the legend. */
  onToggle?: (hidden: ReadonlySet<string>) => void;
}

export interface ChartLegendHandle {
  destroy(): void;
  /** Re-apply hidden series and re-render; pass the chart when upsertChart returned a new instance. */
  refresh(next?: Chart): void;
}

function readStored(key: string | undefined): string[] {
  if (!key) return [];
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(key) ?? 'null');
    return Array.isArray(parsed) ? parsed.filter((v): v is string => typeof v === 'string') : [];
  } catch {
    // Blocked storage or corrupted JSON: show every series.
    return [];
  }
}

/** Hidden series labels stored under `key`, limited to `labels`. Storage failures read as nothing hidden. */
export function readHidden(key: string | undefined, labels: readonly string[]): Set<string> {
  return new Set(readStored(key).filter((v) => labels.includes(v)));
}

function writeHidden(key: string, hidden: string[]): void {
  try {
    localStorage.setItem(key, JSON.stringify(hidden));
  } catch {
    // Non-fatal: the toggle still applies for this page view.
  }
}

function firstColor(value: unknown): string {
  const v = Array.isArray(value) ? value[0] : value;
  return typeof v === 'string' ? v : '';
}

const mounted = new WeakMap<HTMLElement, ChartLegendHandle>();

export function mountChartLegend(host: HTMLElement, initial: Chart, opts: ChartLegendOptions): ChartLegendHandle {
  mounted.get(host)?.destroy();
  host.setAttribute('role', 'group');
  host.setAttribute('aria-label', opts.label);
  let chart = initial;

  const labelOf = (i: number): string => opts.labels?.[i] ?? chart.data.datasets[i]?.label ?? '';

  // Stored labels absent from this render stay in the set so persisting merges instead of dropping them.
  const hidden = new Set<string>(readStored(opts.storageKey));
  chart.data.datasets.forEach((_, i) => {
    if (!chart.isDatasetVisible(i) && labelOf(i)) hidden.add(labelOf(i));
  });

  const persist = (): void => {
    if (opts.storageKey) writeHidden(opts.storageKey, [...hidden]);
  };

  const onClick = (e: Event): void => {
    const btn = (e.target as Element).closest<HTMLButtonElement>('button[data-index]');
    if (!btn || !host.contains(btn)) return;
    const i = Number(btn.dataset.index);
    const label = labelOf(i);
    const visible = hidden.has(label);
    if (visible) hidden.delete(label);
    else hidden.add(label);
    chart.setDatasetVisibility(i, visible);
    chart.update('none');
    btn.setAttribute('aria-pressed', String(visible));
    persist();
    try {
      opts.onToggle?.(new Set(hidden));
    } catch (err) {
      console.error('chart legend onToggle failed', err);
    }
  };

  const render = (): void => {
    host.textContent = '';
    chart.data.datasets.forEach((ds, i) => {
      const label = labelOf(i);
      if (!label) return;
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'chart-legend-chip';
      btn.dataset.index = String(i);
      btn.setAttribute('aria-pressed', String(chart.isDatasetVisible(i)));
      const swatch = document.createElement('span');
      swatch.className = 'chart-legend-swatch';
      swatch.style.setProperty('--legend-color', firstColor(ds.backgroundColor) || firstColor(ds.borderColor));
      const text = document.createElement('span');
      text.textContent = label;
      btn.append(swatch, text);
      host.appendChild(btn);
    });
  };

  const refresh = (next?: Chart): void => {
    if (next) chart = next;
    let changed = false;
    chart.data.datasets.forEach((_, i) => {
      const label = labelOf(i);
      if (!label) return;
      const want = !hidden.has(label);
      if (chart.isDatasetVisible(i) !== want) {
        chart.setDatasetVisibility(i, want);
        changed = true;
      }
    });
    if (changed) chart.update('none');
    render();
  };

  host.addEventListener('click', onClick);
  refresh();

  const handle: ChartLegendHandle = {
    refresh,
    destroy(): void {
      host.removeEventListener('click', onClick);
      host.textContent = '';
      if (mounted.get(host) === handle) mounted.delete(host);
    },
  };
  mounted.set(host, handle);
  return handle;
}
