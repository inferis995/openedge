// A control chart drawn quietly: the points are what is read, the limits are
// grey lines named at their end, red is only for a point that broke a rule.
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';

import type { Characteristic, ChartData } from '@/api/mes';
import { useChartTheme, type ChartTheme } from '@/hooks/useChartTheme';
import { controlChartOptions } from '@/lib/mes';
import { fmtNum, fmtWhen } from '@/lib/mesFormat';

type Option = NonNullable<ReturnType<typeof controlChartOptions>['main'] | ReturnType<typeof controlChartOptions>['disp']>;

function quiet(option: Option, d: ChartData, ct: ChartTheme, dates: boolean) {
    const labels = d.points.map((p) => fmtWhen(p.taken_at));
    const line = (s: (typeof option.series)[number], dashed: boolean) => ({
        ...s, silent: true,
        lineStyle: { width: 1, color: ct.muted, type: dashed ? 'dashed' : 'solid' },
        itemStyle: { color: ct.muted },
        endLabel: { show: true, formatter: s.name, color: ct.muted, distance: 6 },
    });
    return {
        ...option,
        legend: undefined,
        tooltip: { ...option.tooltip, valueFormatter: (v: unknown) => (typeof v === 'number' ? fmtNum(v, 3) : '–') },
        grid: { left: 56, right: 44, top: 14, bottom: dates ? 28 : 12 },
        xAxis: { ...option.xAxis, data: labels, axisLabel: { show: dates, hideOverlap: true, color: ct.muted }, axisTick: { show: false } },
        yAxis: { ...option.yAxis, axisLabel: { color: ct.muted, formatter: (v: number) => fmtNum(v, 3) } },
        // Every point stays drawn on a narrow screen: a hidden one could be the red one.
        series: option.series.map((s, i) => (i === 0 ? { ...s, showAllSymbol: true, lineStyle: { color: ct.series[0], width: 1.5 }, ...(dates ? {} : { itemStyle: { color: ct.series[0] } }) } : line(s, s.name !== 'CL'))),
    };
}

export function ControlChart({ c, data }: { c: Characteristic; data: ChartData }) {
    const { t } = useTranslation();
    const ct = useChartTheme();
    const { main, disp } = useMemo(() => {
        const o = controlChartOptions(data, { ucl: 'UCL', cl: 'CL', lcl: 'LCL', value: t(`mes.spc.point.${c.chart}`), dispersion: t(`mes.spc.disp.${c.chart}`) }, ct);
        return { main: quiet(o.main as Option, data, ct, true), disp: o.disp && quiet(o.disp as Option, data, ct, false) };
    }, [data, c.chart, t, ct]);
    return (
        <div className="space-y-2 p-4">
            <h3 className="text-sm font-semibold">{t(`mes.spc.point.${c.chart}`)}{c.unit && <span className="font-normal text-muted-foreground"> ({c.unit})</span>}</h3>
            <ReactECharts style={{ height: 300 }} option={main} notMerge />
            {disp && <>
                <h3 className="text-sm font-semibold">{t(`mes.spc.disp.${c.chart}`)}</h3>
                <ReactECharts style={{ height: 140 }} option={disp} notMerge />
            </>}
        </div>
    );
}
