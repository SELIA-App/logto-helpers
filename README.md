# logto-helpers

Utilities and configurations for the self-hosted [Logto](https://logto.io) instance behind **SELIA**.

## What's in this repo

| Directory                                           | Purpose                                                                                                        |
| --------------------------------------------------- | -------------------------------------------------------------------------------------------------------------- |
| [`bulgarian-translation/`](./bulgarian-translation) | Full `bg-BG` translation for the Logto sign-in experience, plus a script to upload it via the Management API   |
| [`db-provisioning-and-init.md`](./db-provisioning-and-init.md) | One-time Logto DB setup on Railway Postgres: user and database, isolation, `CREATEROLE` grant, seeding, and revoke |
| [`webhooks-handler/`](./webhooks-handler)           | Go service that receives Logto connector webhooks (email/SMS) and hooks (user-identity-sync, user-backup), with audit logging   |

---

## Deployment (Railway)

Everything in this repo runs on [Railway](https://railway.app), in the same Railway project:

| Railway service          | What it is                                                                 | Deployed from                                                                                     |
| ------------------------ | -------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------- |
| **Logto**                | The Logto server itself                                                    | Railway service                                                                                   |
| **Postgres**             | Shared Postgres instance; holds Logto's `log_to_db`                        | Railway Postgres service; one-time init in [`db-provisioning-and-init.md`](./db-provisioning-and-init.md) |
| **Logto Webhooks Handler** | Go service from [`webhooks-handler/`](./webhooks-handler)               | Railway, from the Dockerfile; an example GitHub Actions deploy is included (see below)            |
| **Audit DB**             | Dedicated Postgres for the webhooks handler's audit log and backups        | Railway Postgres service ([ADR 0004](./webhooks-handler/docs/adr/0004-dedicated-postgres-for-audit-and-backups.md)) |

This repo does not deploy anything by itself. GitHub Actions only runs the
webhooks handler tests ([`test-webhooks-handler.yml`](./.github/workflows/test-webhooks-handler.yml)).
[`.github/workflow-examples/deploy-webhooks-handler.yml`](./.github/workflow-examples/deploy-webhooks-handler.yml)
is an example deploy workflow: it runs the tests, writes build info, and
deploys to a Railway service named `Logto Webhooks Handler` using a
`RAILWAY_TOKEN` repository secret. The comment at its top says how to enable
it. Railway service settings and variables are described in
[`webhooks-handler/README.md`](./webhooks-handler/README.md#deploy-railway).

The rest is not deployed as a service: [`bulgarian-translation/`](./bulgarian-translation)
is uploaded to Logto through the Management API, and [`global.css`](./global.css)
plus the profile-field settings below are applied in the Logto Console.

---

## Forcing Cyrillic-only names on registration

Logto's **Collect user profile** feature lets you add fields to the registration "Tell us about yourself" step. Each field can have a **regex** validation type that rejects input not matching the pattern.

### Setting up the fields

1. Go to **Console → Sign-in & account → Collect user profile**
2. Click **Add profile fields** and add the built-in **Fullname** field (composite: first, middle, last name)
3. Open each name sub-component and configure:
   - **Type**: `Regex`
   - **Pattern**: `^[А-Яа-я\-\s]+$` (see below)
   - **Required**: Yes
4. Save and reorder as needed

### Building the Cyrillic regex

The regex pattern goes in the field's **Pattern** field (without leading/trailing slashes).

| Pattern                   | What it allows                              | Use case                                        |
| ------------------------- | ------------------------------------------- | ----------------------------------------------- |
| `^[А-Яа-я\-\s]+$`         | Bulgarian Cyrillic letters, hyphens, spaces | Names like Иванов, Петър-Стоянов, Мария Иванова |
| `^[А-Яа-яЁё\-\s]+$`       | Above + Russian Ё/ё                         | If you have users with Russian names            |
| `^[А-Яа-яЇїІіЄєҐґ\-\s]+$` | Above + Ukrainian-specific letters          | If you have Ukrainian users                     |

#### Character ranges explained

- `А-Я` — uppercase Cyrillic letters А through Я (covers all 30 Bulgarian letters)
- `а-я` — lowercase Cyrillic letters а through я
- `\-` — literal hyphen (for double-barreled names like Петров-Иванов)
- `\s` — whitespace (for multi-part names)
- `^` and `$` — anchor to start and end, so the **entire** string must match

#### Testing the regex

```bash
# Should match
echo "Иван Иванов" | rg '^[А-Яа-я\-\s]+$' && echo "OK"

# Should NOT match
echo "Ivan Ivanov" | rg '^[А-Яа-я\-\s]+$' && echo "OK" || echo "Rejected (correct)"
```

### Via Management API (automation)

```bash
curl -X PATCH https://<your-logto>/api/custom-profile-fields/givenName \
  -H "Authorization: Bearer <M2M_TOKEN>" \
  -H "Content-Type: application/json" \
  -d '{
    "type": "regex",
    "validation": { "pattern": "^[А-Яа-я\\-\\s]+$" },
    "required": true
  }'
```

Repeat for `familyName`.

---

## Language separation for field descriptions

Logto supports per-locale **labels** for built-in profile fields through the **custom phrases** API, the same mechanism used by our `bulgarian-translation/` scripts. Field descriptions are not localizable via custom phrases.

### How it works

Profile field UI text (label, description, placeholder) is served from Logto's translation layer, not hardcoded on the field itself. You provide translations per language tag (e.g., `bg-BG`, `en`).

### Step 1: Set the fallback text in the Console

When you create a profile field in the Console, the label/description you type becomes the **default (English)** text.

### Step 2: Add Bulgarian translations via the API

Include the field translations in `bg-BG.json` under the `profile` key, then upload with the existing script:

```json
{
  "profile": {
    "givenName": "Собствено име",
    "familyName": "Фамилно име"
  }
}
```

Then run:

```bash
cd bulgarian-translation
LOGTO_ENDPOINT=https://sso.example.com \
M2M_CLIENT_ID=<id> \
M2M_CLIENT_SECRET=<secret> \
node upload-bg.mjs
```

### Step 3: Enable Bulgarian in the Console

**Console → Sign-in & account → Content → Languages** → enable **Bulgarian (bg-BG)** and set as default if needed.

### Key points

- The **regex pattern itself is language-agnostic** — it validates characters, not language
- The **description** (e.g., "Please enter your name in Cyrillic") is what you localize per language
- If a user's browser is set to `bg-BG`, they see the Bulgarian description; otherwise they see the English fallback
- Re-running `upload-bg.mjs` is an **upsert** — it overwrites existing translations without affecting other languages
