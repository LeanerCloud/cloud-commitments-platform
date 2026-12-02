// Legend against real Chart.js 4 visibility semantics and the real upsertChart.
import { Chart, registerables, type ChartConfiguration } from 'chart.js';
import { upsertChart } from '../modules/chart-utils';
import { mountChartLegend, readHidden } from '../lib/chart-legend';
import { localStorageMock } from './setup';

Chart.register(...registerables);
const KEY = 'cudly.legend.f2';
const LABELS = ['Current / Committed', 'Lowest option', 'Upside'];
let host: HTMLElement;
let canvas: HTMLCanvasElement;
let updateSpy: jest.SpyInstance;

function cfg(applyStored: boolean): ChartConfiguration {
  const hidden = applyStored ? readHidden(KEY, LABELS) : new Set<string>();
  return {
    type: 'bar',
    data: {
      labels: ['ec2', 'rds'],
      datasets: LABELS.map((label, i) => ({ label, data: [1, 2], backgroundColor: `#00000${i}`, stack: 's', hidden: hidden.has(label) })),
    },
    options: { animation: false, plugins: { legend: { display: false } } },
  };
}

function make(c: ChartConfiguration): Chart {
  return new Chart(canvas, c);
}

const pressed = () => Array.from(host.querySelectorAll('button')).map((b) => b.getAttribute('aria-pressed'));

beforeEach(() => {
  const store = new Map<string, string>();
  localStorageMock.getItem.mockImplementation((k: string) => store.get(k) ?? null);
  localStorageMock.setItem.mockImplementation((k: string, v: string) => { store.set(k, v); });
  document.body.innerHTML = '<div id="h"></div><canvas id="c"></canvas>';
  host = document.getElementById('h') as HTMLElement;
  canvas = document.getElementById('c') as HTMLCanvasElement;
  jest.spyOn(console, 'error').mockImplementation(() => undefined);
  updateSpy = jest.spyOn(Chart.prototype, 'update').mockImplementation(() => undefined);
});

describe.each([[KEY], [undefined]])('upsert flow storageKey=%s', (storageKey) => {
  test('hidden layer survives upsertChart in place + refresh', () => {
    let chart = make(cfg(false));
    const legend = mountChartLegend(host, chart, { label: 'Layers', storageKey });
    (host.querySelectorAll('button')[2] as HTMLButtonElement).click();
    expect(chart.isDatasetVisible(2)).toBe(false);
    chart = upsertChart(chart, canvas, cfg(false)); // filter change: new dataset objects
    expect(chart.isDatasetVisible(2)).toBe(true); // proves real Chart.js drops meta.hidden
    legend.refresh(chart);
    expect(chart.isDatasetVisible(2)).toBe(false);
    expect(pressed()).toEqual(['true', 'true', 'false']);
    (host.querySelectorAll('button')[2] as HTMLButtonElement).click();
    expect(chart.isDatasetVisible(2)).toBe(true);
  });
  test('rebinds to a new Chart instance', () => {
    const chart = make(cfg(false));
    const legend = mountChartLegend(host, chart, { label: 'Layers', storageKey });
    (host.querySelectorAll('button')[0] as HTMLButtonElement).click();
    chart.destroy();
    const next = make(cfg(false));
    legend.refresh(next);
    expect(next.isDatasetVisible(0)).toBe(false);
    expect(pressed()).toEqual(['false', 'true', 'true']);
  });
});

test('reload without readHidden: mount applies stored state and the first click works', () => {
  localStorageMock.setItem(KEY, JSON.stringify(['Upside']));
  const chart = make(cfg(false));
  mountChartLegend(host, chart, { label: 'Layers', storageKey: KEY });
  const before = { pressed: pressed(), visible: chart.isDatasetVisible(2) };
  (host.querySelectorAll('button')[2] as HTMLButtonElement).click();
  expect({ before, after: chart.isDatasetVisible(2) }).toEqual({ before: { pressed: ['true', 'true', 'false'], visible: false }, after: true });
});

test('reload WITH readHidden applied (documented contract)', () => {
  localStorageMock.setItem(KEY, JSON.stringify(['Upside']));
  const chart = make(cfg(true));
  mountChartLegend(host, chart, { label: 'Layers', storageKey: KEY });
  expect(pressed()).toEqual(['true', 'true', 'false']);
  (host.querySelectorAll('button')[2] as HTMLButtonElement).click();
  expect(chart.isDatasetVisible(2)).toBe(true);
  expect(pressed()).toEqual(['true', 'true', 'true']);
});

test('focus stays on the toggled chip after a click', () => {
  mountChartLegend(host, make(cfg(false)), { label: 'Layers' });
  const b = host.querySelectorAll('button')[1] as HTMLButtonElement;
  b.focus();
  b.click();
  expect(document.activeElement).toBe(b);
});

test('refresh updates the chart only when visibility changed', () => {
  const chart = make(cfg(false));
  const legend = mountChartLegend(host, chart, { label: 'Layers', storageKey: KEY });
  legend.refresh();
  expect(updateSpy).not.toHaveBeenCalled();
  (host.querySelectorAll('button')[0] as HTMLButtonElement).click();
  const next = upsertChart(chart, canvas, cfg(false));
  updateSpy.mockClear();
  legend.refresh(next);
  expect(updateSpy).toHaveBeenCalledWith('none');
});
