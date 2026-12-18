import type { Chart } from 'chart.js';
import type { ChartLegendHandle } from '../lib/chart-legend';
import type { renderSavingsByService } from './byService';

export const dashboardState = {
  // Separate Chart instance for the trend widget so it doesn't conflict with
  // the per-service savings chart instance below.
  savingsTrendChart: null as Chart | null,
  // Chart instance for the per-service savings-range bar chart (issue #765).
  savingsByServiceChart: null as Chart | null,
  savingsByServiceLegend: null as ChartLegendHandle | null,
  // Inputs of the last per-service render, replayed when the color scheme
  // changes (the canvas only picks up new token values on a rebuild, #699).
  lastSavingsByServiceArgs: null as Parameters<typeof renderSavingsByService> | null,
  // Bumped on every upcoming request so a slower, older response cannot
  // overwrite the widget after a newer chip selection rendered (#713).
  upcomingGen: 0,
  // Bumped per loadDashboard so a stale summary response cannot render over a newer filter (P5-5).
  loadGen: 0,
};
