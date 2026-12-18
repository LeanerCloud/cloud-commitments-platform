import { createPlanPreviewView, planPreviewReason } from '../plan-preview-view';

function parts() {
  const mk = (): HTMLElement => document.createElement('div');
  return { tiles: mk(), legend: mk(), canvas: document.createElement('canvas'), reason: mk(), note: mk() };
}

describe('plan preview view loading state', () => {
  test('shows a loading message, not the select-an-account prompt, while the first request is pending', () => {
    const p = parts();
    const view = createPlanPreviewView(p);
    view.render({ kind: 'idle', reason: 'no_accounts' }, 0.8);
    expect(p.reason.textContent).toContain('Select an account');
    expect(view.render({ kind: 'loading' }, 0.8)).toBe(false);
    expect(p.reason.hidden).toBe(false);
    expect(p.reason.textContent).toBe('Loading amounts...');
  });

  test('planPreviewReason stays null for loading so callers decide how to show it', () => {
    expect(planPreviewReason({ kind: 'loading' })).toBeNull();
  });
});

test('loading replaces a showing chart with the loading text', () => {
  const p = parts();
  const handle = { moneyAvailable: true, destroy: jest.fn() };
  jest.spyOn(require('../plan-preview-chart'), 'renderPlanPreviewChart').mockReturnValue(handle);
  const view = createPlanPreviewView(p);
  const { okResponse } = require('./mocks/planPreviewFixture');
  expect(view.render({ kind: 'ok', response: okResponse }, 80)).toBe(true);
  expect(view.render({ kind: 'loading' }, 80)).toBe(false);
  expect(handle.destroy).toHaveBeenCalled();
  expect(p.reason.textContent).toBe('Loading amounts...');
});
