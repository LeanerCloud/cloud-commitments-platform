export const GLOBAL_AUTO_PURCHASE_LABEL = 'Global Auto-Purchase';

/** Opens the setting in a new tab so an unsaved ladder draft or form stays intact. */
export function globalAutoPurchaseLink(text: string = GLOBAL_AUTO_PURCHASE_LABEL): HTMLAnchorElement {
  const a = document.createElement('a');
  a.href = '/admin/purchasing#global-auto-purchase';
  a.target = '_blank';
  a.rel = 'noopener';
  a.textContent = text;
  return a;
}

/** `text` as nodes, with its first "Global Auto-Purchase" turned into the link; the bare text when absent. */
export function withGlobalAutoPurchaseLink(text: string): Node[] {
  const at = text.indexOf(GLOBAL_AUTO_PURCHASE_LABEL);
  if (at < 0) return [document.createTextNode(text)];
  return [
    document.createTextNode(text.slice(0, at)),
    globalAutoPurchaseLink(),
    document.createTextNode(text.slice(at + GLOBAL_AUTO_PURCHASE_LABEL.length)),
  ];
}
