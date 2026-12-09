# Roles and onboarding

```
Global Admin (role=admin, org_id=NULL)
 ├── Sees and manages ALL organizations
 ├── Creates/deletes organizations
 ├── Accesses system settings, audit log, backup/restore
 └── Cannot be scoped to a single org

Org Admin (role=admin, org_id=N)
 ├── Sees ONLY their organization (siloed)
 ├── Invites and manages users in their org
 ├── Configures gateways, tags, alarms, recipes, shifts
 ├── Downloads edge installer ZIP
 ├── Manages webhooks
 └── Cannot access other orgs or system settings

Org User (role=user, org_id=N)
 ├── Read-only: dashboard, trends, alarms, KPIs, OEE
 ├── Can acknowledge alarms
 └── Cannot create, edit, or delete any configuration

Assessor (role=assessor, org_id=N or NULL)
 ├── Runs OT security assessments in its own organization and in the ones it is assigned to
 ├── Reaches an assigned organization through the assessment routes only
 ├── Reaches its incidents only as a member of its incident team (docs/modules/NIS2_INCIDENTS.md)
 └── Elsewhere an Org User (docs/modules/ASSESSMENT.md)
```

## What org admin can do without calling you

Everything from the **Infrastructure** panel (server icon in sidebar):
- Invite users by email → they receive a link and create their own account
- Download the pre-configured edge installer ZIP (no manual .env editing)
- Add/edit/delete gateways and tags
- Configure alarm thresholds per tag
- Create recipes (named setpoints)
- Manage webhooks for external integrations
- View edge online/offline status in real time

## Customer onboarding flow

Everything is automated — zero manual work per customer after initial setup.

```mermaid
flowchart TD
    A[Global admin creates the organization in the UI] --> B["The platform provisions:<br/>Mosquitto DynSec user org-{id} with ACL on uns/{org_id}/#<br/>organization MQTT credentials stored in the database"]
    B --> C["Org admin invites users<br/>(Users → Invites → e-mail)"]
    C --> D["The user receives a one-time link<br/>(/accept-invite?token=…)"]
    D --> E[The user sets a password and signs in: only their organization is visible]
```

**Edge device setup** (also zero manual config for customer):
1. Org admin clicks "Download Edge Installer"
2. Gets a ZIP with `docker-compose.yml` + `.env` pre-filled with their MQTT credentials
3. Runs `docker compose up -d` on their industrial PC
4. Edge appears as "Online" in their dashboard within 30 seconds
