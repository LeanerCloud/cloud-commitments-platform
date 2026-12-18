

function isTokenPair(pair: string): boolean {
  const raw = pair.split('=')[0]!;
  try {
    return decodeURIComponent(raw) === 'token';
  } catch {
    return raw === 'token';
  }
}

// Drops every `token` pair, keeping the others byte-for-byte and in order.
function withoutToken(body: string): string {
  return body.split('&').filter(pair => !isTokenPair(pair)).join('&');
}

// The page URL for the mail body. An approval deep link carries its action
// token in the fragment (or the query, in already-sent mail): drop that param
// (and only that) before sharing.
function feedbackUrl(): string {
  const { origin, pathname, search, hash } = window.location;
  const query = withoutToken(search.replace(/^\?/, ''));
  const frag = withoutToken(hash.replace(/^#/, ''));
  return `${origin}${pathname}${query ? `?${query}` : ''}${frag ? `#${frag}` : ''}`;
}

/**
 * Setup feedback mailto link with template
 */
export function setupFeedbackLink(): void {
  const feedbackLink = document.getElementById('feedback-link') as HTMLAnchorElement;
  if (!feedbackLink) return;

  const feedbackEmail = 'contact@leanercloud.com';
  const subject = 'CUDly Feedback';

  const refreshFeedbackLink = (): void => {
    const body = `Hi CUDly Team,

I'd like to share some feedback about CUDly:


## Feedback Type

[ ] Bug Report
[ ] Feature Request
[ ] General Feedback
[ ] Question


## Description

Please describe your feedback in detail:



## Steps to Reproduce (for bugs)

1.
2.
3.


## Expected vs Actual Behavior (for bugs)

Expected:
Actual:


## Screenshots

Please attach any relevant screenshots to this email.


## Environment

- Browser: ${navigator.userAgent}
- URL: ${feedbackUrl()}
- Date: ${new Date().toISOString()}


---
Thank you for helping us improve CUDly!
`;

    const mailtoUrl = `mailto:${feedbackEmail}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(body)}`;
    feedbackLink.href = mailtoUrl;
  };

  refreshFeedbackLink();
  feedbackLink.onclick = refreshFeedbackLink;
  feedbackLink.onfocus = refreshFeedbackLink;
  feedbackLink.oncontextmenu = refreshFeedbackLink;
}
