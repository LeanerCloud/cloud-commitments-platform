import { setupHtmlDom } from './html-harness';
import { plansState } from '../plansflow/plansState';
import { renderPlanAccountChips } from '../plansflow/planAccounts';

const acct = (n: number) => ({ id: `a${n}`, name: `Acct ${n}`, external_id: `${n}`.repeat(12) });
const chip = () => document.getElementById('plan-accounts-count')?.textContent;

describe('ladder accounts count chip', () => {
  beforeEach(() => { setupHtmlDom(); plansState.planSelectedAccounts = []; });

  test('follows add, remove and clear', () => {
    renderPlanAccountChips();
    expect(chip()).toBe('0 accounts selected');
    plansState.planSelectedAccounts = [acct(1)];
    renderPlanAccountChips();
    expect(chip()).toBe('1 account selected');
    plansState.planSelectedAccounts = [acct(1), acct(2)];
    renderPlanAccountChips();
    expect(chip()).toBe('2 accounts selected');
    document.querySelector<HTMLButtonElement>('.account-chip-remove')!.click();
    expect(chip()).toBe('1 account selected');
    plansState.planSelectedAccounts = [];
    renderPlanAccountChips();
    expect(chip()).toBe('0 accounts selected');
  });
});
