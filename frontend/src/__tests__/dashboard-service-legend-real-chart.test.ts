// Home legend contract against real Chart.js: upsertChart builds a new instance per render under jsdom.
import { Chart, registerables } from 'chart.js';
import { renderSavingsByService } from '../dashboardflow/byService';
import { dashboardState } from '../dashboardflow/dashboardState';
import { localStorageMock } from './setup';

Chart.register(...registerables);
const store = new Map<string, string>();
const rec = (service: string, savings: number) => ({ id: service + savings, provider: 'aws', service, resource_type: 'x', region: 'r', count: 1, term: 1, payment: 'no-upfront', savings, upfront_cost: 0, monthly_cost: 1, cloud_account_id: 'a' }) as never;
const host = (): HTMLElement => document.getElementById('savings-by-service-legend') as HTMLElement;
const chips = (): HTMLButtonElement[] => Array.from(host().querySelectorAll('button'));
const pressed = (): (string | null)[] => chips().map((b) => b.getAttribute('aria-pressed'));
const live = (): Chart => dashboardState.savingsByServiceChart as Chart;

beforeEach(() => {
  store.clear();
  localStorageMock.getItem.mockImplementation((k: string) => store.get(k) ?? null);
  localStorageMock.setItem.mockImplementation((k: string, v: string) => { store.set(k, v); });
  jest.spyOn(console, 'error').mockImplementation(() => undefined);
  jest.spyOn(Chart.prototype, 'update').mockImplementation(() => undefined);
  dashboardState.savingsByServiceChart = null;
  dashboardState.savingsByServiceLegend = null;
  document.body.innerHTML = '<section id="savings-by-service-section"><h3>x</h3><p id="savings-by-service-note"></p><div id="savings-by-service-legend" class="chart-legend hidden"></div><canvas id="savings-by-service-chart"></canvas><p id="savings-by-service-empty" class="hidden"></p></section>';
});
afterEach(() => jest.restoreAllMocks());

test('the legend stays hidden until a chart is drawn', () => {
  expect(host().classList.contains('hidden')).toBe(true);
  renderSavingsByService([rec('ec2', 500)]);
  expect(host().classList.contains('hidden')).toBe(false);
});

test('hidden layers survive re-render, empty then non-empty, and blocked storage', () => {
  renderSavingsByService([rec('ec2', 500)], { ec2: { current_savings: 100 } as never });
  const first = live();
  chips()[1]!.click();
  expect(first.isDatasetVisible(1)).toBe(false);

  renderSavingsByService([rec('ec2', 500), rec('rds', 300)], { ec2: { current_savings: 100 } as never });
  expect(live()).not.toBe(first);
  expect(live().isDatasetVisible(1)).toBe(false);
  expect(pressed()).toEqual(['true', 'false', 'true']);

  renderSavingsByService([]);
  expect(host().classList.contains('hidden')).toBe(true);
  renderSavingsByService([rec('ec2', 500)]);
  expect(host().classList.contains('hidden')).toBe(false);
  expect(live().isDatasetVisible(1)).toBe(false);
  expect(pressed()).toEqual(['true', 'false', 'true']);

  localStorageMock.setItem.mockImplementation(() => { throw new Error('blocked'); });
  chips()[2]!.click();
  renderSavingsByService([rec('ec2', 500), rec('rds', 300)]);
  expect(live().isDatasetVisible(2)).toBe(false);
  expect(pressed()).toEqual(['true', 'false', 'false']);
});
