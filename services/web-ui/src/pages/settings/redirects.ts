/**
 * The addresses settings pages had before they moved into the settings area
 * (or within it), and where they are now. App.tsx mounts one redirect per
 * entry, so bookmarks, links in e-mails and the docs keep working; the test
 * checks every target is a settings entry.
 */
export const LEGACY_SETTINGS_REDIRECTS: Record<string, string> = {
    '/organizations': '/settings/organizations',
    '/users': '/settings/users',
    '/energy/settings': '/settings/modules/energy',
    '/alarm-escalation': '/settings/notifications/escalation',
    '/erp-connectors': '/settings/integrations/erp',
    '/i3x': '/settings/integrations/i3x',
    // The i3X explorer is a developer tool (Sistema › Strumenti sviluppatore).
    '/i3x/explorer': '/settings/system/developer',
    '/connected-apps': '/settings/integrations/apps',
    '/security': '/settings/security',
    '/audit': '/settings/security/audit',
    '/infrastructure': '/settings/system/infrastructure',
    '/fleet': '/settings/system/fleet',
    '/releases': '/settings/system/releases',
    '/diagnostics': '/settings/system/diagnostics',
    '/mqtt-monitor': '/settings/system/mqtt-monitor',
    '/compliance/retention': '/settings/modules/retention',
    // OEE profiles are configuration: Impostazioni › Moduli (docs/reference/MODULES.md).
    '/oee-profiles': '/settings/modules/oee-profiles',
};
