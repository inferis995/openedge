// Pieces the assessment pages share: the organization the assessor works
// in, the status badge, the charts (compliance per domain, SL-A against
// SL-T per FR) and the downloads.
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import { ExternalLink } from '@/components/icons';
import type { AssessmentStatus, EvidenceLink, Text, ZoneScore } from '@/api/assessment';
import { allSettingsItems, scopeAllows } from '@/components/layout/navigation';
import { StatusBadge } from '@/components/ui/status-badge';
import { chartBase, useChartTheme } from '@/hooks/useChartTheme';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { useAuthStore } from '@/stores/useAuthStore';
import { tx } from '@/lib/assessment';
import { NativeSelect } from '@/components/ui/native-select';

/** The organization picker of an assessor assigned to several. */
export function OrgPicker({ className }: { className?: string }) {
    const { t } = useTranslation();
    const { org, setOrg, orgs, isGlobal } = useAssessmentOrg();
    if (isGlobal || orgs.length < 2) return null;
    return (
        <label className={className}>
            <span className="sr-only">{t('asm.org_pick')}</span>
            <NativeSelect aria-label={t('asm.org_pick')}  value={org ?? ''}
                onChange={(e) => setOrg(Number(e.target.value))}>
                {orgs.map((o) => <option key={o.id} value={o.id}>{o.name || `#${o.id}`}</option>)}
            </NativeSelect>
        </label>
    );
}

export function StatusPill({ status }: { status: AssessmentStatus }) {
    const { t } = useTranslation();
    const tone = status === 'frozen' ? 'good' : status === 'review' ? 'info' : 'warning';
    return <StatusBadge tone={tone}>{t(`asm.status.${status}`)}</StatusBadge>;
}

/** What a framework's score does not measure, next to the score. */
export function ScoreNote({ note, lang }: { note: Text | undefined; lang: string }) {
    const text = tx(note, lang);
    if (!text) return null;
    return <p className="rounded-md border border-status-info/40 bg-status-info/10 p-3 text-sm" role="note">{text}</p>;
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
        <div className="rounded-lg border p-3 text-sm" data-testid="openedge-evidence">
            <p className="font-medium">{t('asm.iv.openedge_evidence')}</p>
            <p className="text-xs text-muted-foreground">{t('asm.iv.openedge_evidence_help')}</p>
            <ul className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
                {shown.map((l) => {
                    const label = tx(l.label, i18n.language);
                    const open = inside && mayOpen(l.page);
                    return (
                        <li key={l.page + label}>
                            {open
                                ? <Link to={l.page} target="_blank" rel="noopener" className="inline-flex items-center gap-1 text-primary underline-offset-2 hover:underline">{label}<ExternalLink className="size-3" aria-hidden /></Link>
                                : label}
                        </li>
                    );
                })}
            </ul>
        </div>
    );
}

/** SL-A against SL-T per FR for the zones of an IEC 62443 assessment. */
export function SLRadar({ zones, height = 320 }: { zones: ZoneScore[]; height?: number }) {
    const { t } = useTranslation();
    const c = useChartTheme();
    if (zones.length === 0) return null;
    const base = chartBase(c);
    const frs = zones[0].frs.map((f) => f.fr);
    const series = [
        { name: t('asm.sl_target'), value: zones[0].frs.map((f) => f.sl_target), lineStyle: { type: 'dashed' as const }, itemStyle: { color: c.muted } },
        ...zones.map((z, i) => ({ name: `${t('asm.sl_achieved')} · ${z.name}`, value: z.frs.map((f) => f.sl_achieved), areaStyle: { opacity: 0.12 },
            itemStyle: { color: c.series[i % c.series.length] } })),
    ];
    const option = {
        ...base,
        tooltip: { ...base.tooltip, trigger: 'item' },
        legend: { ...base.legend, bottom: 0, type: 'scroll' },
        radar: {
            indicator: frs.map((f) => ({ name: f, max: 4 })), radius: '62%', splitNumber: 4,
            axisName: { color: c.muted }, splitLine: { lineStyle: { color: c.grid } }, splitArea: { show: false }, axisLine: { lineStyle: { color: c.grid } },
        },
        series: [{ type: 'radar', data: series }],
    };
    return <ReactECharts style={{ height }} option={option} notMerge aria-label={t('asm.sl_chart')} />;
}

