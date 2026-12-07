import { useMemo } from 'react';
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
    return {
        dark,
        text: dark ? '#e4e4e7' : '#27272a',
        muted: dark ? '#a1a1aa' : '#52525b',
        grid: dark ? '#3f3f46' : '#e4e4e7',
        tooltipBg: dark ? '#18181b' : '#ffffff',
        tooltipBorder: dark ? '#3f3f46' : '#e4e4e7',
        good: tokenColor('--status-good', dark ? '#4ade80' : '#15803d'),
        warning: tokenColor('--status-warning', dark ? '#fbbf24' : '#b45309'),
        critical: tokenColor('--status-critical', dark ? '#f87171' : '#b91c1c'),
        info: tokenColor('--status-info', dark ? '#38bdf8' : '#0369a1'),
        neutral: tokenColor('--status-neutral', dark ? '#a1a1aa' : '#525252'),
        series: dark
            ? ['#60a5fa', '#fbbf24', '#34d399', '#f472b6', '#a78bfa', '#fb923c']
            : ['#2563eb', '#d97706', '#059669', '#db2777', '#7c3aed', '#ea580c'],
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

/** The parts of an ECharts option every chart shares: text, axes, tooltip. */
export function chartBase(c: ChartTheme) {
    return {
        backgroundColor: 'transparent',
        textStyle: { color: c.text },
        color: c.series,
        tooltip: { backgroundColor: c.tooltipBg, borderColor: c.tooltipBorder, textStyle: { color: c.text } },
        legend: { textStyle: { color: c.muted } },
    };
}

/** An axis styled for the theme; merge with the axis' own settings. */
export function themedAxis<T extends object>(c: ChartTheme, axis: T): T {
    const a = axis as { axisLabel?: object; axisLine?: object; splitLine?: object; nameTextStyle?: object };
    return {
        ...axis,
        axisLabel: { color: c.muted, ...a.axisLabel },
        axisLine: { lineStyle: { color: c.grid }, ...a.axisLine },
        splitLine: { lineStyle: { color: c.grid }, ...a.splitLine },
        nameTextStyle: { color: c.muted, ...a.nameTextStyle },
    };
}
