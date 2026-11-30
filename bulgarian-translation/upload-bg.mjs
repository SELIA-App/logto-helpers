#!/usr/bin/env node
// Upload Bulgarian (bg) custom phrases to a Logto instance via the Management API.
//
// Prerequisites:
//   1. Create an M2M application in Logto Console -> Applications -> Machine-to-machine
//   2. Grant it the "Management API" resource with "all" scope
//   3. Fill in the env vars below (or export them before running)
//
// Usage:
//   LOGTO_ENDPOINT=https://your-tenant.logto.app \
//   M2M_CLIENT_ID=your_client_id \
//   M2M_CLIENT_SECRET=your_client_secret \
//   node upload-bg.mjs

import { readFileSync } from 'fs';
import { fileURLToPath } from 'url';
import { dirname, join } from 'path';

const LOGTO_ENDPOINT = process.env.LOGTO_ENDPOINT?.replace(/\/$/, '');
const M2M_CLIENT_ID = process.env.M2M_CLIENT_ID;
const M2M_CLIENT_SECRET = process.env.M2M_CLIENT_SECRET;
const LANGUAGE_TAG = 'bg-BG';

if (!LOGTO_ENDPOINT || !M2M_CLIENT_ID || !M2M_CLIENT_SECRET) {
  console.error('Missing required env vars: LOGTO_ENDPOINT, M2M_CLIENT_ID, M2M_CLIENT_SECRET');
  process.exit(1);
}

const __dirname = dirname(fileURLToPath(import.meta.url));
const phrases = JSON.parse(readFileSync(join(__dirname, 'bg-BG.json'), 'utf8'));

// 1. Get access token via client_credentials
console.log('==> Fetching access token...');
const tokenRes = await fetch(`${LOGTO_ENDPOINT}/oidc/token`, {
  method: 'POST',
  headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
  body: new URLSearchParams({
    grant_type: 'client_credentials',
    client_id: M2M_CLIENT_ID,
    client_secret: M2M_CLIENT_SECRET,
    resource: 'https://default.logto.app/api',
    scope: 'all',
  }),
});

if (!tokenRes.ok) {
  console.error('ERROR: Token request failed', tokenRes.status, await tokenRes.text());
  process.exit(1);
}

const { access_token } = await tokenRes.json();
console.log('==> Access token obtained.');

// 2. Upload custom phrases
console.log(`==> Uploading Bulgarian phrases to ${LOGTO_ENDPOINT}/api/custom-phrases/${LANGUAGE_TAG} ...`);
const uploadRes = await fetch(`${LOGTO_ENDPOINT}/api/custom-phrases/${LANGUAGE_TAG}`, {
  method: 'PUT',
  headers: {
    'Authorization': `Bearer ${access_token}`,
    'Content-Type': 'application/json',
  },
  body: JSON.stringify(phrases),
});

const body = await uploadRes.text();
console.log(`==> HTTP status: ${uploadRes.status}`);
console.log('==> Response:', body);

if (!uploadRes.ok) {
  console.error('ERROR: Upload failed.');
  process.exit(1);
}

console.log('==> Bulgarian phrases uploaded successfully.');
