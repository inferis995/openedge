// The menu entries of the Assessment module (Sicurezza OT pack,
// docs/modules/ASSESSMENT.md): kept here so that navigation.ts changes by one line
// each. The module catalog's nav_paths hide them when the organization
// switched the module off.
import { ListChecks, ShieldCheck } from '@/components/icons';
import type { NavSection, SettingsItem } from './navigation';

/** Sicurezza OT: the assessments and the remediation actions. */
export const otSecuritySection: NavSection = {
    key: 'asm.nav.section', icon: ShieldCheck,
    items: [
        { key: 'asm.nav.assessments', path: '/assessments', icon: ShieldCheck, hint: 'asm.nav.hint.assessments' },
        { key: 'asm.nav.actions', path: '/assessments/actions', icon: ListChecks, hint: 'asm.nav.hint.actions' },
    ],
};

/** Impostazioni › Moduli: assessors, the organization's questions, the catalogs. */
export const assessmentSettingsItems: SettingsItem[] = [
    { key: 'asm.nav.settings', path: '/settings/modules/assessment', icon: ShieldCheck, hint: 'asm.nav.hint.settings', scope: 'all' },
];
