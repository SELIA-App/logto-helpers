# Logto Database Provisioning & Init

Logto runs on its own database and user inside the shared Railway Postgres
instance. Creating them is a one-time setup, together with a few Logto-specific
grants that Logto needs and that a plain "create user and database" step does
not give. This document describes the whole procedure.

## The roles involved

Verified against the Logto source (`packages/cli/src/commands/database/seed/tenant.ts`,
`packages/schemas/tables/_before_all.sql` / `_after_all.sql`):

| Role                             | Created by               | Attributes                           | Purpose                                                    |
| -------------------------------- | ------------------------ | ------------------------------------ | ---------------------------------------------------------- |
| `log_to_user`                    | manual (step 1)          | `LOGIN`, db owner                    | Management connection (`DB_URL`); runs seed/alterations    |
| `logto_tenant_log_to_db`         | seed (`_before_all.sql`) | `NOLOGIN`, `NOINHERIT`               | Parent/group role; holds all table grants and RLS policies |
| `logto_tenant_log_to_db_admin`   | seed                     | `LOGIN`, `INHERIT`, member of parent | Admin tenant; Logto connects as it at runtime              |
| `logto_tenant_log_to_db_default` | seed                     | `LOGIN`, `INHERIT`, member of parent | Default tenant; Logto connects as it at runtime            |

**Important:** tenant roles are real login roles. Logto stores their
credentials in the `tenants` table (`db_user`, `db_user_password`) and opens a
**separate direct connection per tenant** (`getTenantDatabaseDsn` in core). It
does _not_ use `SET ROLE`. RLS on the tables (`db_user = current_user`) is what
isolates tenant data.

## One-time init procedure

All SQL below runs as the Postgres superuser (`POSTGRES_URL` from the Railway
Postgres service) unless stated otherwise.

### 1. Create the user and database

Generate a strong, alphanumeric-only password (Logto's connection string
handling is simplest without special characters), then:

```sql
CREATE USER log_to_user WITH LOGIN PASSWORD '<password>';
CREATE DATABASE log_to_db OWNER log_to_user;
\c log_to_db
ALTER SCHEMA public OWNER TO log_to_user;
```

Store the password in the Logto service's Railway variables (as part of
`DB_URL`), not in this repo.

### 2. Isolate the database

```sql
REVOKE CONNECT ON DATABASE log_to_db FROM PUBLIC;
GRANT CONNECT ON DATABASE log_to_db TO log_to_user;
```

Do the same for every other service database on the instance, so that no role
can reach a database that isn't its own.

### 3. Temporarily grant CREATEROLE

```sql
ALTER USER log_to_user WITH CREATEROLE;
```

### 4. Seed the database

Either let Logto seed on first boot, or run it explicitly with the Logto CLI:

```bash
npx @logto/cli db seed -u 'postgresql://log_to_user:<pass>@<host>:5432/log_to_db'
```

This creates the schema, the admin data, the parent role, and the per-tenant
login roles (`admin`, `default`).

### 5. Grant CONNECT to the tenant roles

Step 2 granted `CONNECT` only to `log_to_user`. Tenant roles log in directly,
so they need it too. The grant on the parent covers every current and future
tenant role (they are `INHERIT` members); the explicit grants make it obvious:

```sql
GRANT CONNECT ON DATABASE log_to_db TO "logto_tenant_log_to_db";
GRANT CONNECT ON DATABASE log_to_db TO "logto_tenant_log_to_db_admin";
GRANT CONNECT ON DATABASE log_to_db TO "logto_tenant_log_to_db_default";
```

Without this, Logto fails on tenant connections with
`permission denied for database "log_to_db"`.

### 6. Revoke CREATEROLE again

```sql
ALTER USER log_to_user WITH NOCREATEROLE;
```

**Caution:** re-grant `CREATEROLE` temporarily before any operation that
creates roles again — re-seeding, restoring into a fresh database, or (on
multi-tenant setups) creating a new tenant.

## Isolation notes

Resulting picture:

- `log_to_user` and the tenant roles can connect **only** to `log_to_db`
  (tenant roles via the grants from step 5).
- No Logto role can reach any other service's database, as long as those have
  `CONNECT` revoked from `PUBLIC` too, with grants only to their own user.
- Within `log_to_db`, tenant data is separated by RLS
  (`db_user = current_user`), set up by the seed.
- The `postgres` superuser bypasses all of this by design.

## Verify

```sql
-- CREATEROLE off after init, no superuser
SELECT rolname, rolcanlogin, rolcreaterole, rolsuper
FROM pg_roles WHERE rolname LIKE 'log%' ORDER BY rolname;

-- Tenant roles are members of the parent role
SELECT r.rolname AS member, g.rolname AS parent
FROM pg_auth_members m
JOIN pg_roles r ON r.oid = m.member
JOIN pg_roles g ON g.oid = m.roleid
WHERE g.rolname = 'logto_tenant_log_to_db';

-- ACL: no PUBLIC entry; log_to_user and the tenant roles have CONNECT
SELECT datname, datacl FROM pg_database WHERE datname = 'log_to_db';
```
