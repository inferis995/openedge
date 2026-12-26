// The names of the audit log's actions. The server writes codes
// ("ot_asset.vulnerability.decide"): what was touched, then what was done.
// Both halves are translated on their own, so that a new action of a known
// kind reads well without anyone adding it here. What no handler records
// itself is named after its route (internal/audit/changes.go): plurals and
// hyphens, and "create" for whatever is asked with a POST.
import type { TFunction } from 'i18next';

/** What was touched: the start of the code (the longest that fits wins) and the name it has in the menu. */
const OBJECTS: Record<string, string> = {
    alarm: 'nav.alarms', alarms: 'nav.alarms', 'alarm.escalation_policy': 'nav.alarm_escalation', 'alarms.escalation-policies': 'nav.alarm_escalation',
    'alarm.oncall_schedule': 'nav.alarm_escalation', 'alarm.oncall_override': 'nav.alarm_escalation', 'tags.alarms': 'nav.alarms',
    areas: 'nav.areas', article: 'nav.articles', auth: 'settings.item.access', assessment: 'auditPage.obj.assessment',
    'automation.calendar': 'auditPage.obj.calendar', 'automation.scene': 'auditPage.obj.scene', 'automation.schedule': 'auditPage.obj.schedule',
    backup: 'settings.item.backup', 'system.backup': 'settings.item.backup', 'backup-download': 'settings.item.backup', restore: 'settings.item.backup', bacnet: 'auditPage.obj.schedule',
    batch: 'auditPage.obj.batch', batches: 'auditPage.obj.batch', 'batch.recipe': 'auditPage.obj.master_recipe', 'batch-recipes': 'auditPage.obj.master_recipe', 'batch-equipment': 'auditPage.obj.batch', capa: 'auditPage.obj.capa', config: 'auditPage.obj.system',
    calc: 'nav.calculated_tags', 'calculated-tags': 'nav.calculated_tags', certificates: 'auditPage.obj.certificate', server_certificate: 'auditPage.obj.certificate',
    cmms: 'nav.section.cmms', 'cmms.work_order': 'nav.cmms', 'cmms.work-orders': 'nav.cmms', 'cmms.part': 'nav.cmms_parts', 'cmms.asset': 'nav.cmms_assets', 'cmms.plan': 'nav.cmms_assets',
    'custom-kpis': 'nav.kpis', custom_fields: 'nav.custom_fields', decoders: 'nav.gateways', downtime: 'nav.downtime', 'mes.downtime': 'nav.downtime', 'mes.reason': 'nav.downtime', 'mes.detector': 'nav.downtime',
    edge: 'settings.item.edge', energy: 'nav.section.energy', equipment: 'auditPage.obj.machine', engineering: 'auditPage.obj.engineering', erp: 'nav.erp_connectors', 'mes.erp': 'nav.erp_connectors', esign: 'nav.signatures',
    favorites: 'nav.favorites', fdd: 'nav.fdd', forecast: 'nav.forecasts', gateway: 'nav.gateways', gateways: 'nav.gateways', gs1: 'nav.traceability', haccp: 'nav.haccp', history: 'nav.historian',
    i3x: 'nav.i3x', incident: 'nis2.nav.incidents', inventory: 'nav.inventory', interlock: 'auditPage.obj.interlock', labor: 'auditPage.obj.labor', machine: 'auditPage.obj.machine', maintenance: 'nav.maintenance', mqtt: 'settings.item.mqtt_logins',
    mes: 'nav.section.production', 'mes.order': 'nav.production_orders', 'mes.operation': 'nav.production_orders', 'mes.lot': 'nav.traceability', 'mes.characteristic': 'nav.spc',
    nc: 'auditPage.obj.nc', nis2: 'nis2reg.nav.title', 'nis2-registers': 'nis2reg.nav.title', oauth: 'nav.connected_apps',
    occupancy: 'auditPage.obj.occupancy', oee: 'auditPage.obj.oee', organizations: 'nav.organizations', organization: 'nav.organizations', org: 'nav.organizations', 'organization.modules': 'settings.item.modules',
    'organizations.api-keys': 'settings.item.api_keys', 'organizations.invites': 'settings.item.invites', 'organizations.webhooks': 'settings.item.webhooks',
    'organizations.mqtt-clients': 'settings.item.mqtt_logins', 'organizations.mqtt-forwards': 'settings.item.mqtt_forwards',
    'ot-assets': 'auditPage.obj.ot_asset', ot_asset: 'auditPage.obj.ot_asset', ot_zone: 'auditPage.obj.ot_zone', ot_conduit: 'auditPage.obj.ot_zone',
    ot_ids: 'auditPage.obj.ot_ids', ot_risk: 'auditPage.obj.ot_risk', points: 'protocolServers.nav', protocol_servers: 'protocolServers.nav', production_orders: 'nav.production_orders', push: 'settings.item.channels', pv: 'nav.pv',
    quality: 'auditPage.obj.quality', 'quality.nc': 'auditPage.obj.nc', 'quality.capa': 'auditPage.obj.capa', 'quality.characteristics': 'nav.spc',
    resources: 'nav.resources', recipe: 'nav.recipes', recipes: 'nav.recipes', release: 'nav.releases', releases: 'nav.releases', report: 'nav.reports', reports: 'nav.reports', rule: 'nav.rules', rules: 'nav.rules',
    scheduling: 'auditPage.obj.scheduling', sequence: 'auditPage.obj.sequence', sequence_runs: 'auditPage.obj.sequence', settings: 'nav.settings', siem: 'siem.nav.settings', shiftlog: 'auditPage.obj.shiftlog', shift_log: 'auditPage.obj.shiftlog', shifts: 'nav.shifts',
    sites: 'nav.sites', soe: 'auditPage.obj.soe', 'special-systems': 'auditPage.obj.special_systems', special_systems: 'auditPage.obj.special_systems',
    synoptics: 'nav.synoptics', system: 'auditPage.obj.system', tag: 'nav.tags', tags: 'nav.tags', traceability: 'nav.traceability', trend_views: 'nav.trend', uns: 'nav.uns',
    'tenant-billing': 'auditPage.obj.tenant_billing', tenant_billing: 'auditPage.obj.tenant_billing', user: 'nav.users', users: 'nav.users', water: 'nav.water',
};

/** What was done: the last word of the code. */
const VERBS: Record<string, string> = {
    create: 'create', created: 'create', add: 'create', record: 'create', update: 'update', save: 'update', set: 'update', settings: 'update', delete: 'delete', remove: 'delete',
    write: 'write', load: 'load', import: 'import', export: 'export', run: 'run', generate: 'generate', start: 'start', stop: 'stop', command: 'command', state: 'state',
    release: 'release', confirm: 'confirm', approve: 'approve', submit: 'submit', sign: 'sign', cancel: 'cancel', close: 'close', complete: 'complete', hold: 'hold',
    activate: 'activate', apply: 'apply', override: 'override', bypass: 'bypass', enable: 'enable', publish: 'publish', issue: 'issue', ack: 'confirm', acknowledge: 'confirm', sync: 'sync',
    note: 'note', handover: 'handover', decide: 'decide', assign: 'assign', unassign: 'unassign', review: 'review', accept: 'accept', revoke: 'revoke',
    answer: 'answer', action: 'action', evidence: 'evidence', timeline: 'timeline', significance: 'significance', investigate: 'investigate', quantity: 'quantity',
    file: 'file', restore: 'restore', reset: 'reset', test: 'test', reveal: 'reveal',
    pause: 'pause', resume: 'resume', abort: 'abort', reopen: 'reopen', preview: 'preview', rotate: 'rotate', shelve: 'shelve', unshelve: 'unshelve',
    out_of_service: 'out_of_service', return_to_service: 'return_to_service',
};

/** Signing in and what goes with it, and what one word says better than two. */
const SESSION: Record<string, string> = {
    login: 'login', 'auth.login': 'login', logout: 'logout', 'auth.logout': 'logout', sso_login: 'sso_login',
    mfa_enroll: 'mfa_enroll', mfa_verify: 'mfa_verify', mfa_verify_recovery: 'mfa_recovery', 'auth.login.create': 'login', 'auth.logout.create': 'logout',
    'auth.mfa.enable.create': 'mfa_enroll', 'auth.mfa.setup.create': 'mfa_enroll', 'auth.mfa.enroll.finish.create': 'mfa_enroll',
    'restore.create': 'restore', 'restore.start.create': 'restore', sso_config_update: 'sso_config_update', sso_config_delete: 'sso_config_delete',
};

/** A part of a code, as it is written or in the singular with underscores ("ot-zones" is "ot_zone"). */
const objectOf = (key: string): string | undefined => {
    const flat = key.replace(/-/g, '_');
    return OBJECTS[key] ?? OBJECTS[flat] ?? OBJECTS[flat.replace(/s$/, '')];
};

/** Asked with a POST, and nothing is created. */
const NOT_CREATED = new Set(['discover', 'enabled', 'evaluate', 'learn', 'match', 'parse', 'recompute', 'refresh', 'republish-retained', 'retry']);

/** What was done; undefined where the code does not say it well enough to name it. */
function verbOf(rest: string[]): string | undefined {
    const last = rest[rest.length - 1];
    const before = rest[rest.length - 2] ?? '';
    const asked = VERBS[before.replace(/-/g, '_')];
    // "batches.release.create" is a release, and to take a bypass away does not delete the interlock.
    if (last === 'create') return asked ?? (NOT_CREATED.has(before) ? undefined : VERBS[last]);
    if (last === 'delete' && (asked === 'bypass' || asked === 'override')) return undefined;
    return VERBS[last];
}

/** "Tag, scrittura" for `tag.write`; null for a code this version does not know. */
export function auditActionName(code: string, t: TFunction): string | null {
    if (SESSION[code]) return t(`auditPage.verb.${SESSION[code]}`);
    const parts = code.split('.');
    let object: string | undefined;
    let rest: string[] = [];
    // From the first word, then from the next: "utility.pv.plants" is found at "pv".
    for (let from = 0; from < parts.length - 1 && !object; from++) {
        for (let to = parts.length; to > from && !object; to--) {
            object = objectOf(parts.slice(from, to).join('.'));
            rest = parts.slice(to);
        }
    }
    object ??= OBJECTS[code];
    if (!object) return null;
    const verb = verbOf(rest);
    if (code === 'backup' || !verb) return t(object);
    return t('auditPage.object_verb', { object: t(object), verb: t(`auditPage.verb.${verb}`).toLowerCase() });
}
