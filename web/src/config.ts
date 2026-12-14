// Single place for the product name and public links.
export const APP_NAME = "BoxShip";
export const DEVELOPER = "Fahed Alhammadi";
/** The About page footer (global rule: no "All rights reserved" there). */
export const COPYRIGHT = `© 2026 ${DEVELOPER}`;

/** Where a user whose password an admin set is sent until they change it. */
export const FORCED_PASSWORD_PATH = "/settings/account/password";

const REPO ="https://github.com/Fahed-Alhammadi/BoxShip";
export const WEBSITE_URL = "https://fahed-alhammadi.github.io/BoxShip/";
export const LINKS = {
  help: `${REPO}#readme`,
  feedback: `${REPO}/issues`,
  website: WEBSITE_URL,
  privacy: `${WEBSITE_URL}privacy.html`,
  source: REPO,
  changelog: `${REPO}/blob/main/CHANGELOG.md`,
} as const;

/** Release notes of `version` on GitHub; the changelog for a build that is not a release. */
export function releaseNotesUrl(version: string | undefined): string {
  return version && /^\d+\.\d+\.\d+$/.test(version) ? `${REPO}/releases/tag/v${version}` : LINKS.changelog;
}
