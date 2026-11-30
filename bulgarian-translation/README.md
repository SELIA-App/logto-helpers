# Bulgarian (bg-BG) Translation for Logto

Uploads a full Bulgarian translation to a self-hosted Logto instance via the Management API.

## Files

| File | Description |
|------|-------------|
| `bg-BG.json` | Bulgarian translations for all Logto sign-in experience phrases |
| `upload-bg.mjs` | Node.js script that authenticates and uploads the translations |

---

## 1. Create a Machine-to-Machine application in Logto

1. Open your Logto Admin Console (e.g. `https://sso-admin.example.com/console`)
2. Go to **Applications** → **Create application**
3. Select **Machine-to-machine** as the application type
4. Give it a name (e.g. `Translation Uploader`) and click **Create**
5. Copy the **App ID** and **App secret** from the app detail page — you'll need them below

## 2. Grant the Management API role

1. On the same app detail page, go to the **Permissions** tab
2. Click **Assign roles**
3. Select the built-in **Logto Management API access** role
4. Save

---

## 3. Run the upload script

Requires Node.js 18+ (uses native `fetch` and top-level `await`).

```bash
cd bulgarian-translation

LOGTO_ENDPOINT=https://sso.example.com \
M2M_CLIENT_ID=<your-app-id> \
M2M_CLIENT_SECRET=<your-app-secret> \
node upload-bg.mjs
```

### Environment variables

| Variable | Description | Example |
|----------|-------------|---------|
| `LOGTO_ENDPOINT` | Base URL of your Logto instance (no trailing slash, no `/console`) | `https://sso.example.com` |
| `M2M_CLIENT_ID` | App ID of the M2M application | `abc123...` |
| `M2M_CLIENT_SECRET` | App secret of the M2M application | `xyz789...` |

### Expected output

```
==> Fetching access token...
==> Access token obtained.
==> Uploading Bulgarian phrases to https://sso.example.com/api/custom-phrases/bg-BG ...
==> HTTP status: 200
==> Response: ...
==> Bulgarian phrases uploaded successfully.
```

---

## 4. Enable Bulgarian in the Console

After uploading, go to **Console → Sign-in experience → Content → Languages**, enable **Bulgarian (bg-BG)**, and set it as default if needed.

---

## Updating translations

Edit `bg-BG.json` and re-run the script. The API call is an upsert — it will overwrite the existing translations.
