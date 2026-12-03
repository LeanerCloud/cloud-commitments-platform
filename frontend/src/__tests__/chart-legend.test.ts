import type { Chart } from 'chart.js';
import { mountChartLegend, readHidden, type ChartLegendOptions } from '../lib/chart-legend';
import { localStorageMock } from './setup';

interface Ds { label: string; backgroundColor?: unknown; borderColor?: unknown; hidden?: boolean }

type Fake = { data: { datasets: Ds[] }; update: jest.Mock; isDatasetVisible: jest.Mock; setDatasetVisibility: jest.Mock };
function fakeChart(datasets: Ds[]): Fake {
  const chart: Fake = {
    data: { datasets },
    update: jest.fn(),
    isDatasetVisible: jest.fn((i: number) => !chart.data.datasets[i]?.hidden),
    setDatasetVisibility: jest.fn((i: number, v: boolean) => {
      const d = chart.data.datasets[i];
      if (d) d.hidden = !v;
    }),
  };
  return chart;
}

const mount = (h: HTMLElement, c: Fake, o: ChartLegendOptions) => mountChartLegend(h, c as unknown as Chart, o);
const L = { label: 'Series' };
const KEY = 'cudly.legend.test';
let host: HTMLElement;
const chips = () => Array.from(host.querySelectorAll('button'));
const color = (i: number): string => (chip(i).querySelector('.chart-legend-swatch') as HTMLElement).style.getPropertyValue('--legend-color');
const chip = (i: number): HTMLButtonElement => {
  const b = chips()[i];
  if (!b) throw new Error(`no chip ${i}`);
  return b;
};

beforeEach(() => {
  localStorageMock.getItem.mockReset();
  localStorageMock.setItem.mockReset();
  const store = new Map<string, string>();
  localStorageMock.getItem.mockImplementation((k: string) => store.get(k) ?? null);
  localStorageMock.setItem.mockImplementation((k: string, v: string) => { store.set(k, v); });
  document.body.innerHTML = '<div id="h"></div>';
  host = document.getElementById('h') as HTMLElement;
});

describe('mountChartLegend', () => {
  const sets = (): Ds[] => [
    { label: 'Current', backgroundColor: '#111111' },
    { label: 'Lowest', borderColor: '#222222' },
    { label: 'Upside', backgroundColor: ['#333333', '#444444'] },
  ];

  test('renders one button chip per dataset with label, color and aria-pressed', () => {
    const chart = fakeChart(sets());
    chart.setDatasetVisibility(1, false);
    mount(host, chart, L);
    expect(host.getAttribute('role')).toBe('group');
    expect(host.getAttribute('aria-label')).toBe('Series');
    expect(chips().map((b) => b.textContent)).toEqual(['Current', 'Lowest', 'Upside']);
    expect(chips().map((b) => b.getAttribute('aria-pressed'))).toEqual(['true', 'false', 'true']);
    expect(chips().every((b) => b.type === 'button')).toBe(true);
    expect(color(0)).toBe('#111111');
    expect(color(1)).toBe('#222222');
    expect(color(2)).toBe('#333333');
  });

  test('onToggle fires once per toggle with a copy of the hidden set, not on mount or destroy', () => {
    const onToggle = jest.fn();
    const chart = fakeChart(sets());
    const handle = mount(host, chart, { ...L, onToggle });
    expect(onToggle).not.toHaveBeenCalled();
    chip(1).click();
    expect(onToggle).toHaveBeenCalledTimes(1);
    expect([...onToggle.mock.calls[0][0]]).toEqual(['Lowest']);
    chip(1).click();
    expect(onToggle).toHaveBeenCalledTimes(2);
    expect([...onToggle.mock.calls[1][0]]).toEqual([]);
    expect([...onToggle.mock.calls[0][0]]).toEqual(['Lowest']);
    handle.refresh();
    handle.destroy();
    expect(onToggle).toHaveBeenCalledTimes(2);
  });

  test('a throwing onToggle does not break the toggle', () => {
    const err = jest.spyOn(console, 'error').mockImplementation(() => undefined);
    const chart = fakeChart(sets());
    mount(host, chart, { ...L, onToggle: () => { throw new Error('boom'); } });
    chip(0).click();
    expect(chart.setDatasetVisibility).toHaveBeenCalledWith(0, false);
    expect(chip(0).getAttribute('aria-pressed')).toBe('false');
    expect(err).toHaveBeenCalled();
    err.mockRestore();
  });

  test('click toggles the right dataset, updates the chart and flips aria-pressed', () => {
    const chart = fakeChart(sets());
    mount(host, chart, L);
    chip(1).click();
    expect(chart.setDatasetVisibility).toHaveBeenCalledWith(1, false);
    expect(chart.update).toHaveBeenCalledWith('none');
    expect(chip(1).getAttribute('aria-pressed')).toBe('false');
    chip(1).click();
    expect(chart.setDatasetVisibility).toHaveBeenLastCalledWith(1, true);
    expect(chip(1).getAttribute('aria-pressed')).toBe('true');
  });

  test('chips are native buttons so Enter and Space reach the click handler', () => {
    const chart = fakeChart(sets());
    mount(host, chart, L);
    chip(0).focus();
    expect(document.activeElement).toBe(chip(0));
    chip(0).click();
    expect(chart.setDatasetVisibility).toHaveBeenCalledWith(0, false);
  });

  test('persists hidden labels and restores them via readHidden', () => {
    const chart = fakeChart(sets());
    mount(host, chart, { label: 'Series', storageKey: KEY });
    chip(2).click();
    expect(JSON.parse(localStorageMock.getItem(KEY) as string)).toEqual(['Upside']);
    expect(readHidden(KEY, ['Current', 'Lowest', 'Upside'])).toEqual(new Set(['Upside']));
    chip(2).click();
    expect(JSON.parse(localStorageMock.getItem(KEY) as string)).toEqual([]);
  });

  test('throwing localStorage never breaks the legend or readHidden', () => {
    localStorageMock.getItem.mockImplementation(() => { throw new Error('blocked'); });
    localStorageMock.setItem.mockImplementation(() => { throw new Error('quota'); });
    expect(readHidden(KEY, ['a'])).toEqual(new Set());
    const chart = fakeChart(sets());
    expect(() => mount(host, chart, { label: 'Series', storageKey: KEY })).not.toThrow();
    expect(() => chip(0).click()).not.toThrow();
    expect(chip(0).getAttribute('aria-pressed')).toBe('false');
    expect(chart.setDatasetVisibility).toHaveBeenCalledWith(0, false);
  });

  test('refresh re-reads renamed and added datasets', () => {
    const chart = fakeChart(sets());
    const legend = mount(host, chart, L);
    (chart.data.datasets[0] as Ds).label = 'Renamed';
    chart.data.datasets.push({ label: 'Fourth', backgroundColor: '#555555' });
    chart.data.datasets[1] = { label: 'Lowest', borderColor: '#999999' };
    legend.refresh();
    expect(chips().map((b) => b.textContent)).toEqual(['Renamed', 'Lowest', 'Upside', 'Fourth']);
    expect(color(1)).toBe('#999999');
    chip(3).click();
    expect(chart.setDatasetVisibility).toHaveBeenCalledWith(3, false);
  });

  test('destroy removes chips and listeners', () => {
    const chart = fakeChart(sets());
    const legend = mount(host, chart, L);
    legend.destroy();
    expect(host.children).toHaveLength(0);
    const stray = document.createElement('button');
    stray.dataset.index = '0';
    host.appendChild(stray);
    stray.click();
    expect(chart.setDatasetVisibility).not.toHaveBeenCalled();
  });

  test('labels are rendered as text, never HTML', () => {
    const chart = fakeChart([{ label: '<img src=x onerror=alert(1)>', backgroundColor: '#111111' }]);
    mount(host, chart, L);
    expect(host.querySelector('img')).toBeNull();
    expect(chip(0).textContent).toBe('<img src=x onerror=alert(1)>');
  });

  test('opts.labels overrides the dataset labels used for chips and storage', () => {
    const chart = fakeChart([{ label: 'a', backgroundColor: '#111111' }]);
    mount(host, chart, { label: 'Series', labels: ['Shown'], storageKey: KEY });
    expect(chip(0).textContent).toBe('Shown');
    chip(0).click();
    expect(JSON.parse(localStorageMock.getItem(KEY) as string)).toEqual(['Shown']);
  });
});

describe('hidden state across upsertChart', () => {
  const fresh = (): Ds[] => [
    { label: 'Current', backgroundColor: '#111111' },
    { label: 'Lowest', backgroundColor: '#222222' },
  ];

  test.each([[undefined], [KEY]])('toggle survives swapped dataset objects (storageKey=%s)', (storageKey) => {
    const chart = fakeChart(fresh());
    const legend = mount(host, chart, { label: 'Series', storageKey });
    chip(1).click();
    chart.data.datasets = fresh();
    expect(chart.isDatasetVisible(1)).toBe(true);
    legend.refresh();
    expect(chart.isDatasetVisible(1)).toBe(false);
    expect(chip(1).getAttribute('aria-pressed')).toBe('false');
    expect(chip(0).getAttribute('aria-pressed')).toBe('true');
  });

  test('refresh(newChart) rebinds clicks and re-applies hidden labels', () => {
    const first = fakeChart(fresh());
    const legend = mount(host, first, L);
    chip(0).click();
    const second = fakeChart(fresh());
    legend.refresh(second as unknown as Chart);
    expect(second.isDatasetVisible(0)).toBe(false);
    expect(chip(0).getAttribute('aria-pressed')).toBe('false');
    chip(1).click();
    expect(second.setDatasetVisibility).toHaveBeenCalledWith(1, false);
    expect(first.setDatasetVisibility).not.toHaveBeenCalledWith(1, false);
  });

  test('seeds hidden state from datasets the caller already hid', () => {
    const chart = fakeChart([{ label: 'a', hidden: true }, { label: 'b' }]);
    const legend = mount(host, chart, L);
    chart.data.datasets = [{ label: 'a' }, { label: 'b' }];
    legend.refresh();
    expect(chart.isDatasetVisible(0)).toBe(false);
  });

  test('persisting keeps stored labels of series missing from this render', () => {
    localStorageMock.setItem(KEY, JSON.stringify(['Gone']));
    const chart = fakeChart(fresh());
    mount(host, chart, { label: 'Series', storageKey: KEY });
    chip(0).click();
    expect(JSON.parse(localStorageMock.getItem(KEY) as string)).toEqual(['Gone', 'Current']);
  });

  test('empty-label datasets get no chip', () => {
    const chart = fakeChart([{ label: '' }, { label: 'b' }]);
    mount(host, chart, L);
    expect(chips().map((b) => b.textContent)).toEqual(['b']);
  });

  test('mounting twice on one host replaces the first legend', () => {
    const old = fakeChart(fresh());
    const next = fakeChart(fresh());
    mount(host, old, L);
    mount(host, next, L);
    chip(0).click();
    expect(old.setDatasetVisibility).not.toHaveBeenCalled();
    expect(next.setDatasetVisibility).toHaveBeenCalledWith(0, false);
  });
});

describe('readHidden', () => {
  test('ignores unknown labels', () => {
    localStorageMock.setItem(KEY, JSON.stringify(['a', 'gone']));
    expect(readHidden(KEY, ['a', 'b'])).toEqual(new Set(['a']));
  });
  test('ignores corrupted JSON and wrong shapes', () => {
    for (const raw of ['{not json', '{"a":1}', '"a"', '[1,null,"a"]']) {
      localStorageMock.setItem(KEY, raw);
      expect(readHidden(KEY, ['a']).has('a')).toBe(raw === '[1,null,"a"]');
    }
  });
});
