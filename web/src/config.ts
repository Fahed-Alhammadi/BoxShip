// Single place for the product name and public links; custom branding replaces the name later.
export const APP_NAME = "BoxShip";
export const COPYRIGHT = "© 2026 Fahed Alhammadi. All rights reserved.";

/** Where a user whose password an admin set is sent until they change it. */
export const FORCED_PASSWORD_PATH = "/settings/account/password";

const REPO ="https://github.com/Fahed-Alhammadi/BoxShip";
export const WEBSITE_URL = "https://fahed-alhammadi.github.io/BoxShip/";
export const LINKS = {
  help: `${REPO}#readme`,
  feedback: `${REPO}/issues`,
  website: WEBSITE_URL,
  privacy: `${WEBSITE_URL}privacy.html`,
  license: `${REPO}/blob/main/LICENSE`,
} as const;
