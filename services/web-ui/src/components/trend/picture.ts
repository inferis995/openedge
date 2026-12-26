import type { HistoryAnalysis } from '@/api/history';
import { chartTheme, CHART_FONT, type ChartTheme } from '@/hooks/useChartTheme';
import { isState } from '@/lib/trendData';
import { formatValue, NONE } from '@/lib/trendFormat';
import { FONT, fitted, paint, type Shade } from './chart/paint';
import { colorOf, dashOf, layScene, type ChartSpec, type SceneData } from './chart/scene';

/** The colours of the light theme, whatever the one on screen: a picture ends up on paper. */
export function paperTheme(): ChartTheme {
    const root = document.documentElement, dark = root.classList.contains('dark');
    root.classList.remove('dark');
    try { return chartTheme(false); } finally { if (dark) root.classList.add('dark'); }
}

export interface PictureText {
    title: string;
    /** Period and zone. */
    subtitle: string;
    made: string;
    columns: { min: string; average: string; max: string };
    paths: (id: number) => string;
}

const MARGIN = 28, ROW = 22, WIDTH = 1600, CHART = 760;

/** The chart with its title, period, zone and pens, as a picture of its own: not a photograph of the screen. */
export function drawPicture(spec: ChartSpec, data: SceneData, shades: Shade[], stats: ReadonlyMap<number, HistoryAnalysis> | undefined, text: PictureText): HTMLCanvasElement {
    const theme = paperTheme();
    const paper: ChartSpec = { ...spec, theme, highlighted: null };
    const pens = spec.pens.filter(p => !p.hidden);
    const canvas = document.createElement('canvas');
    const ratio = 2;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error('no canvas');
    ctx.font = FONT;
    const measure = (s: string) => ctx.measureText(s).width;
    const width = WIDTH - 2 * MARGIN;
    const first = layScene(paper, data, { width, height: CHART, scroll: 0 }, measure);
    // All the lanes, also those that scroll on screen.
    const scene = first.total > first.axisTop ? layScene(paper, data, { width, height: CHART + first.total - first.axisTop, scroll: 0 }, measure) : first;
    const top = 92, table = top + scene.height + 24;
    canvas.width = WIDTH * ratio;
    canvas.height = (table + ROW * (pens.length + 1) + MARGIN) * ratio;
    ctx.scale(ratio, ratio);
    ctx.fillStyle = theme.tooltipBg;
    ctx.fillRect(0, 0, WIDTH, canvas.height / ratio);
    ctx.textBaseline = 'middle';
    const write = (s: string, x: number, y: number, font = FONT, color = theme.text, align: CanvasTextAlign = 'left') => {
        ctx.font = font; ctx.fillStyle = color; ctx.textAlign = align;
        ctx.fillText(s, x, y);
    };
    write(text.title, MARGIN, MARGIN + 8, `600 24px ${CHART_FONT}`);
    write(text.subtitle, MARGIN, MARGIN + 38, `15px ${CHART_FONT}`);
    write(text.made, WIDTH - MARGIN, MARGIN + 38, FONT, theme.muted, 'right');

    ctx.save();
    ctx.translate(MARGIN, top);
    paint(ctx, scene, paper, data, shades);
    ctx.restore();

    const right = [WIDTH - MARGIN - 320, WIDTH - MARGIN - 180, WIDTH - MARGIN - 40];
    if (stats) [text.columns.min, text.columns.average, text.columns.max].forEach((s, i) => write(s, right[i], table, FONT, theme.muted, 'right'));
    pens.forEach((p, i) => {
        const y = table + ROW * (i + 1), s = stats?.get(p.id);
        ctx.strokeStyle = colorOf(theme, p.slot);
        ctx.lineWidth = 3;
        ctx.setLineDash(dashOf(p.slot));
        ctx.beginPath(); ctx.moveTo(MARGIN, y); ctx.lineTo(MARGIN + 28, y); ctx.stroke();
        ctx.setLineDash([]);
        write(p.label, MARGIN + 38, y, `600 13px ${CHART_FONT}`);
        const x = MARGIN + 38 + ctx.measureText(p.label).width + 12;
        ctx.font = FONT;
        write(fitted(ctx, text.paths(p.id), right[0] - 90 - x), x, y, FONT, theme.muted);
        const figure = (v: number | null | undefined) => (isState(p.tag) || v === null || v === undefined ? NONE : `${formatValue(v, p.tag.decimals, spec.lang)} ${p.tag.unit}`);
        if (stats) [s?.min, s?.average, s?.max].forEach((v, k) => write(figure(v), right[k], y, FONT, theme.text, 'right'));
    });
    return canvas;
}

export const toBlob = (c: HTMLCanvasElement): Promise<Blob> =>
    new Promise((ok, no) => { c.toBlob(b => (b ? ok(b) : no(new Error('no picture'))), 'image/png'); });

/** Only the picture goes to the printer, on a sheet laid on its side. */
export function printPicture(c: HTMLCanvasElement, title: string): void {
    const frame = document.createElement('iframe');
    frame.style.cssText = 'position:fixed;width:0;height:0;border:0';
    document.body.append(frame);
    const doc = frame.contentDocument, win = frame.contentWindow;
    if (!doc || !win) { frame.remove(); return; }
    doc.title = title;
    const style = doc.createElement('style');
    style.textContent = '@page{size:landscape;margin:10mm}body{margin:0}img{display:block;max-width:100%;max-height:100vh;margin:auto}';
    const img = doc.createElement('img');
    img.onload = () => { win.focus(); win.print(); setTimeout(() => frame.remove(), 60_000); };
    img.src = c.toDataURL('image/png');
    doc.head.append(style);
    doc.body.append(img);
}
