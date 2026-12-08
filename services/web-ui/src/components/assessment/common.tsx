// Pieces the assessment pages share: the organization the assessor works
// in, the status badge, the charts (compliance per domain, SL-A against
// SL-T per FR) and the downloads.
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import type { AssessmentStatus, ZoneScore } from '@/api/assessment';
import { StatusBadge } from '@/components/ui/status-badge';
import { chartBase, useChartTheme } from '@/hooks/useChartTheme';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';

/** The organization picker of an assessor assigned to several. */
export function OrgPicker({ className }: { className?: string }) {
    const { t } = useTranslation();
    const { org, setOrg, orgs, isGlobal } = useAssessmentOrg();
    if (isGlobal || orgs.length < 2) return null;
    return (
        <label className={className}>
            <span className="sr-only">{t('asm.org_pick')}</span>
            <select aria-label={t('asm.org_pick')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={org ?? ''}
                onChange={(e) => setOrg(Number(e.target.value))}>
                {orgs.map((o) => <option key={o.id} value={o.id}>{o.name || `#${o.id}`}</option>)}
            </select>
        </label>
    );
}

export function StatusPill({ status }: { status: AssessmentStatus }) {
    const { t } = useTranslation();
    const tone = status === 'frozen' ? 'good' : status === 'review' ? 'info' : 'warning';
    return <StatusBadge tone={tone}>{t(`asm.status.${status}`)}</StatusBadge>;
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

