import { confirmDialog } from '../confirmDialog';

export interface OverRecommendedItem {
  index: number;
  description: string;
  recommended: number;
  requested: number;
}

export type QuantityRefusal =
  | { kind: 'above_recommended'; items: OverRecommendedItem[]; requiredConfirmation: string }
  | { kind: 'recommendation_changed'; items: OverRecommendedItem[] };

export const RECOMMENDATION_CHANGED_MESSAGE =
  'Recommendations changed since this page loaded. Refresh recommendations and review before purchasing.';

function parseOverRecommendedItems(raw: unknown): OverRecommendedItem[] {
  if (!Array.isArray(raw)) return [];
  const items: OverRecommendedItem[] = [];
  for (const entry of raw) {
    if (!entry || typeof entry !== 'object') continue;
    const rec = entry as Record<string, unknown>;
    const recommended = typeof rec['recommended'] === 'number' ? rec['recommended'] : NaN;
    const requested = typeof rec['requested'] === 'number' ? rec['requested'] : NaN;
    if (!Number.isFinite(recommended) || !Number.isFinite(requested)) continue;
    items.push({
      index: typeof rec['index'] === 'number' ? rec['index'] : items.length,
      description: typeof rec['description'] === 'string' && rec['description'] ? rec['description'] : 'Commitment',
      recommended,
      requested,
    });
  }
  return items;
}

export function parseQuantityRefusal(err: unknown): QuantityRefusal | null {
  if (!err || typeof err !== 'object') return null;
  const e = err as { status?: number; details?: Record<string, unknown> };
  if (e.status !== 422 || !e.details) return null;
  const code = e.details['code'];
  const items = parseOverRecommendedItems(e.details['over_recommended']);
  if (code === 'RECOMMENDATION_CHANGED') {
    return { kind: 'recommendation_changed', items };
  }
  if (code === 'QUANTITY_ABOVE_RECOMMENDED') {
    const phrase = e.details['required_confirmation'];
    if (typeof phrase === 'string' && phrase.trim().length > 0) {
      return { kind: 'above_recommended', items, requiredConfirmation: phrase };
    }
  }
  return null;
}

export function promptQuantityOverride(
  refusal: Extract<QuantityRefusal, { kind: 'above_recommended' }>,
  opts?: { contextLabel?: string; replacedPhrase?: boolean },
): Promise<boolean> {
  const body = document.createElement('div');
  body.className = 'quantity-override-details';

  if (opts?.replacedPhrase) {
    const notice = document.createElement('p');
    notice.className = 'quantity-override-updated';
    notice.textContent = 'Recommendations changed while confirming. Review the updated counts and type the new phrase below.';
    body.appendChild(notice);
  }

  const intro = document.createElement('p');
  intro.textContent = opts?.contextLabel
    ? `Requested quantity for ${opts.contextLabel} exceeds the current recommendation:`
    : 'Requested quantity exceeds the current recommendation:';
  body.appendChild(intro);

  if (refusal.items.length > 0) {
    const list = document.createElement('ul');
    list.className = 'quantity-override-list';
    for (const item of refusal.items) {
      const li = document.createElement('li');
      li.textContent = `${item.description}: requested ${item.requested}, recommended ${item.recommended}`;
      list.appendChild(li);
    }
    body.appendChild(list);
  }

  return confirmDialog({
    title: 'Quantity exceeds recommendation',
    body,
    confirmLabel: 'Override and buy',
    destructive: true,
    requireText: refusal.requiredConfirmation,
  });
}
