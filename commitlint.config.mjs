// Commitlint configuration for scbake.
// See docs/COMMIT_MESSAGES.md for the human-readable conventions.
//
// This file must be an ES module (.mjs): the commitlint GitHub Action does not
// support CommonJS `.js` config files.
export default {
  extends: ['@commitlint/config-conventional'],
  rules: {
    // Allow long URLs and fenced content in bodies/footers.
    'body-max-line-length': [0, 'always'],
    'footer-max-line-length': [0, 'always'],
  },
  // Dependabot's generated subject ("Bump ...") starts uppercase, which
  // config-conventional rejects. The workflow skips Dependabot-authored PRs,
  // but a human PR that merges master also carries those commits into the PR's
  // commit list, and the commitlint action lints every commit in that list.
  // Ignore the generated dependency-bump subject everywhere so that merge does
  // not fail on commits that were already accepted on master.
  ignores: [
    (message) => /^[a-z]+\((?:deps|deps-dev)\): bump /i.test(message),
  ],
};
