// Pieces the assessment pages share: the organization the assessor works
// in, the status, what a page shows without an organization, the links to
// the evidence OpenEdge holds.
import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Building2, ExternalLink } from '@/components/icons';
import type { AssessmentStatus, EvidenceLink, RemediationAction, Text } from '@/api/assessment';
import { allSettingsItems, scopeAllows } from '@/components/layout/navigation';
import { EmptyState } from '@/components/ui/empty-state';
import { NativeSelect } from '@/components/ui/native-select';
import { PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { useAuthStore } from '@/stores/useAuthStore';
import { tx } from '@/lib/assessment';
import { cn } from '@/lib/utils';
import { fmtDay } from './format';

/** The organization picker of an assessor assigned to several. */
export function OrgPicker({ className }: { className?: string }) {
    const { t } = useTranslation();
    const { org, setOrg, orgs, isGlobal } = useAssessmentOrg();
    if (isGlobal || orgs.length < 2) return null;
    return (
        <label className={className}>
            <span className="sr-only">{t('asm.org_pick')}</span>
            <NativeSelect aria-label={t('asm.org_pick')} value={org ?? ''}
                onChange={(e) => setOrg(Number(e.target.value))}>
                {orgs.map((o) => <option key={o.id} value={o.id}>{o.name || `#${o.id}`}</option>)}
            </NativeSelect>
        </label>
    );
}

/** What a page shows before it knows which organization to work in: its header stays, then why it is empty. */
export function NoOrg({ header }: { header: ReactNode }) {
    const { t } = useTranslation();
    const { isGlobal, loading } = useAssessmentOrg();
    return (
        <div className="space-y-6">
            {header}
            {loading ? <PageSkeleton /> : (
                <div className="rounded-lg border bg-card"><EmptyState icon={Building2} title={t(isGlobal ? 'asm.pick_org' : 'asm.no_org')}
                    description={t(isGlobal ? 'asm.pick_org_help' : 'asm.no_org_help')} /></div>
            )}
        </div>
    );
}

export function StatusPill({ status }: { status: AssessmentStatus }) {
    const { t } = useTranslation();
    return <StatusBadge tone={status === 'frozen' ? 'good' : 'info'}>{t(`asm.status.${status}`)}</StatusBadge>;
}

/** What a framework's score does not measure, next to the score. */
export function ScoreNote({ note, lang }: { note: Text | undefined; lang: string }) {
    const text = tx(note, lang);
    if (!text) return null;
    return <p className="max-w-[90ch] text-sm text-muted-foreground" role="note">{text}</p>;
}

/** Who does an action and by when, in a line; red once the date has gone by. */
export function ActionLine({ action: a, className }: { action: RemediationAction | undefined; className?: string }) {
    const { t, i18n } = useTranslation();
    if (!a) return <span className={cn('text-muted-foreground', className)}>{t('asm.no_action')}</span>;
    const due = fmtDay(a.due_at, i18n.language);
    return (
        <span className={className}>
            <span>{a.owner || t('asm.act.no_owner')}</span>
            <span className="text-muted-foreground">, {t(`asm.action_status.${a.status}`).toLowerCase()}</span>
            {due && <span className={cn('block', a.overdue ? 'text-status-critical' : 'text-muted-foreground')}>{t(a.overdue ? 'asm.act.was_due' : 'asm.act.by', { date: due })}</span>}
        </span>
    );
}

/**
 * The pages of OpenEdge that may hold a requirement's evidence, of the
 * modules that are on for the assessed organization. They are links for who
 * can open them: an external assessor works in the assessments of another
 * organization only, and each settings page says whose it is.
 */
export function EvidenceLinks({ org, links, modules }: { org: number; links: EvidenceLink[] | undefined; modules: string[] | undefined }) {
    const { t, i18n } = useTranslation();
    const user = useAuthStore((s) => s.user);
    const shown = (links ?? []).filter((l) => !l.module || (modules ?? []).includes(l.module));
    if (shown.length === 0) return null;
    const access = { isAdmin: user?.role === 'admin', isGlobalAdmin: user?.role === 'admin' && !user.org_id, isOrgScoped: !!user?.org_id };
    const inside = access.isGlobalAdmin || user?.org_id === org;
    const settings = new Map(allSettingsItems().map((i) => [i.path, i.scope]));
    const mayOpen = (page: string) => {
        const path = page.replace(/[?#].*$/, '');
        return !path.startsWith('/settings') || scopeAllows(settings.get(path) ?? 'admin', access);
    };
    return (
        <div className="text-sm" data-testid="openedge-evidence">
            <h3 className="font-semibold">{t('asm.iv.openedge_evidence')}</h3>
            <ul className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
                {shown.map((l) => {
                    const label = tx(l.label, i18n.language);
                    const open = inside && mayOpen(l.page);
                    return (
                        <li key={l.page + label}>
                            {open
                                ? <Link to={l.page} target="_blank" rel="noopener" className="inline-flex items-center gap-1 text-primary underline-offset-2 hover:underline max-sm:min-h-10">{label}<ExternalLink className="size-3.5" aria-hidden /></Link>
                                : label}
                        </li>
                    );
                })}
            </ul>
            <p className="mt-1 text-xs text-muted-foreground">{t('asm.iv.openedge_evidence_help')}</p>
        </div>
    );
}
