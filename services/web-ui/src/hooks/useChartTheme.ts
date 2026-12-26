import { useMemo } from 'react';
import i18n from '@/i18n';
import { formatLocale } from '@/lib/historyFormat';
import { useThemeStore } from '@/stores/useThemeStore';

/** The colours a chart needs, from the design tokens of the theme on screen. */
export interface ChartTheme {
    dark: boolean;
    text: string;
    muted: string;
    grid: string;
    tooltipBg: string;
    tooltipBorder: string;
    good: string;
    warning: string;
    critical: string;
    info: string;
    neutral: string;
    /** The series colours, in order: readable on both backgrounds. */
    series: string[];
}

/** "152 75% 26%" (a --status-* token) as a colour ECharts understands. */
export function tokenColor(name: string, fallback: string): string {
    if (typeof window === 'undefined') return fallback;
    const raw = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    const m = raw.match(/^(-?[\d.]+)\s+([\d.]+)%\s+([\d.]+)%$/);
    return m ? `hsl(${m[1]}, ${m[2]}%, ${m[3]}%)` : fallback;
}

export function chartTheme(dark: boolean): ChartTheme {
    const token = (name: string, day: string, night: string) => tokenColor(name, dark ? night : day);
    return {
        dark,
        text: token('--foreground', '#1b2428', '#e6eaea'),
        muted: token('--muted-foreground', '#545f64', '#a5b1b5'),
        grid: token('--border', '#cdd3d2', '#3d4549'),
        tooltipBg: token('--popover', '#ffffff', '#282f34'),
        tooltipBorder: token('--input', '#96a2a5', '#6a777c'),
        good: token('--status-good', '#0f6c3e', '#68cb99'),
        warning: token('--status-warning', '#8f4c00', '#f7bf45'),
        critical: token('--status-critical', '#b61e17', '#fa8a7a'),
        info: token('--status-info', '#0c5a97', '#79c3f1'),
        neutral: token('--status-neutral', '#596469', '#a5b1b5'),
        series: [
            token('--chart-1', '#0074b9', '#6c9fd8'),
            token('--chart-2', '#d57113', '#e28122'),
            token('--chart-3', '#00a692', '#35b49c'),
            token('--chart-4', '#64399d', '#9169d0'),
            token('--chart-5', '#835a00', '#987001'),
            token('--chart-6', '#af4687', '#b44988'),
        ],
    };
}

/**
 * The chart colours of the current theme. ECharts draws on a canvas and
 * does not read CSS: without this, axis labels stay dark grey on the dark
 * background and tooltips stay white.
 */
export function useChartTheme(): ChartTheme {
    const theme = useThemeStore((s) => s.theme);
    return useMemo(() => chartTheme(theme === 'dark'), [theme]);
}

/** A canvas does not inherit the page's font. */
export const CHART_FONT = "'Sofia Sans', 'DIN Alternate', 'Segoe UI', system-ui, sans-serif";

/** The parts of an ECharts option every chart shares: text, axes, tooltip. */
export function chartBase(c: ChartTheme) {
    return {
        backgroundColor: 'transparent',
        textStyle: { color: c.text, fontFamily: CHART_FONT, fontSize: 13 },
        color: c.series,
        tooltip: {
            backgroundColor: c.tooltipBg, borderColor: c.tooltipBorder, borderWidth: 1, borderRadius: 4, padding: [8, 12],
            textStyle: { color: c.text, fontFamily: CHART_FONT, fontSize: 14 }, extraCssText: 'box-shadow: var(--shadow-md);',
        },
        legend: { textStyle: { color: c.text, fontSize: 13 }, itemWidth: 14, itemHeight: 3, icon: 'rect' },
    };
}

/** An axis styled for the theme; merge with the axis' own settings. */
export function themedAxis<T extends object>(c: ChartTheme, axis: T): T {
    // ECharts writes 1,500 in every language.
    const number = 'type' in axis && axis.type === 'value' ? { formatter: (v: number) => v.toLocaleString(formatLocale(i18n.language)) } : {};
    const a = axis as { axisLabel?: object; axisLine?: object; splitLine?: object; nameTextStyle?: object };
    return {
        ...axis,
        axisLabel: { color: c.muted, fontSize: 13, ...number, ...a.axisLabel },
        axisLine: { lineStyle: { color: c.grid }, ...a.axisLine },
        splitLine: { lineStyle: { color: c.grid }, ...a.splitLine },
        nameTextStyle: { color: c.muted, fontSize: 13, ...a.nameTextStyle },
    };
}
