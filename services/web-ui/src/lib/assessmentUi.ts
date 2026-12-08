// Charts and downloads of the assessment pages.
import type { FrameworkScore } from '@/api/assessment';
import { chartBase, type ChartTheme } from '@/hooks/useChartTheme';
import { tx } from '@/lib/assessment';
import { saveBlob } from '@/lib/download';
import { showApiError } from '@/lib/api-error-handler';

/** Compliance per domain of a framework: a radar from three domains, bars below. */
export function domainChart(f: FrameworkScore, lang: string, c: ChartTheme, label: string) {
    const base = chartBase(c);
    const names = f.domains.map((d) => tx(d.name, lang));
    const values = f.domains.map((d) => (d.compliance == null ? 0 : d.compliance));
    if (f.domains.length >= 3) {
        return {
            ...base,
            tooltip: { ...base.tooltip, trigger: 'item' },
            radar: {
                indicator: names.map((n) => ({ name: n.length > 26 ? n.slice(0, 25) + '…' : n, max: 100 })),
                radius: '62%',
                axisName: { color: c.muted, fontSize: 11 },
                splitLine: { lineStyle: { color: c.grid } },
                splitArea: { show: false },
                axisLine: { lineStyle: { color: c.grid } },
            },
            series: [{ type: 'radar', name: label, data: [{ value: values, name: label }], areaStyle: { opacity: 0.15 }, itemStyle: { color: c.series[0] } }],
        };
    }
    return {
        ...base,
        grid: { left: 40, right: 10, top: 10, bottom: 40 },
        xAxis: { type: 'category', data: names, axisLabel: { color: c.muted } },
        yAxis: { type: 'value', max: 100, axisLabel: { color: c.muted }, splitLine: { lineStyle: { color: c.grid } } },
        series: [{ type: 'bar', data: values, itemStyle: { color: c.series[0] } }],
    };
}

/** Downloads a report or an export. */
export async function download(get: () => Promise<Blob>, name: string, failed: string) {
    try {
        saveBlob(await get(), name);
    } catch (e) {
        showApiError(e, failed);
    }
}
