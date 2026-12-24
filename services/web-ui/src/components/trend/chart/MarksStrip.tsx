import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Bell, MessageSquare, PlugZap } from '@/components/icons';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { formatInstant, formatSpan } from '@/lib/trendFormat';
import { cn } from '@/lib/utils';
import { xOf, type ChartSpec, type Scene } from './scene';
import type { Mark } from './types';

const ICONS = { alarm: Bell, outage: PlugZap, note: MessageSquare } as const;
const TONES: Record<Mark['tone'], string> = {
    critical: 'bg-signal-critical', warning: 'bg-signal-warning', info: 'bg-signal-info', neutral: 'bg-signal-neutral',
};
const RANK: Mark['tone'][] = ['critical', 'warning', 'info', 'neutral'];
/** Narrower than this it cannot be hit: what is that close opens together. */
const MIN_WIDTH = 14;

interface Group { x: number; width: number; marks: Mark[] }

/** Marks that would lie on each other become one, which lists them. */
export function grouped(marks: Mark[], scene: Scene, now: number): Group[] {
    const out: Group[] = [];
    const end = scene.left + scene.plotWidth;
    for (const m of [...marks].sort((a, b) => a.from - b.from)) {
        const to = m.to ?? (m.open ? now : m.from);
        if (to < scene.window.from || m.from > scene.window.to) continue;
        const a = Math.max(scene.left, xOf(scene, m.from)), b = Math.min(end, xOf(scene, to));
        const width = Math.max(MIN_WIDTH, b - a), x = Math.min(Math.max(scene.left, b - a < MIN_WIDTH ? (a + b) / 2 - MIN_WIDTH / 2 : a), end - width);
        const last = out[out.length - 1];
        if (last && x < last.x + last.width + 1) {
            last.width = Math.max(last.width, x + width - last.x);
            last.marks.push(m);
        } else out.push({ x, width, marks: [m] });
    }
    return out;
}

export function MarksStrip({ scene, marks, rows, now, spec, onPoint, onMark }: {
    scene: Scene | null; marks: Mark[]; rows: Mark['kind'][]; now: number; spec: ChartSpec;
    onPoint: (m: Mark | null) => void;
    onMark?: (m: Mark) => void;
}) {
    const { t } = useTranslation();
    const names = { alarm: t('trendPage.alarms'), outage: t('trendPage.outages'), note: t('trendPage.notes') };
    return (
        <div className="shrink-0 border-b">
            {rows.map(kind => (
                <Row key={kind} kind={kind} name={names[kind]} scene={scene} marks={marks} now={now} spec={spec} onPoint={onPoint} onMark={onMark} />
            ))}
        </div>
    );
}

function Row({ kind, name, scene, marks, now, spec, onPoint, onMark }: {
    kind: Mark['kind']; name: string; scene: Scene | null; marks: Mark[]; now: number; spec: ChartSpec;
    onPoint: (m: Mark | null) => void; onMark?: (m: Mark) => void;
}) {
    const { t } = useTranslation();
    const Icon = ICONS[kind];
    const own = useMemo(() => marks.filter(m => m.kind === kind), [marks, kind]);
    const groups = scene ? grouped(own, scene, now) : [];
    return (
        <div className="relative h-6 max-sm:h-8" role="group" aria-label={name}>
            <span className="absolute left-1.5 top-1/2 -translate-y-1/2 text-muted-foreground" title={name}><Icon size={16} /></span>
            {groups.map(g => {
                const tone = RANK.find(r => g.marks.some(m => m.tone === r)) ?? 'neutral';
                const [first] = g.marks;
                const title = g.marks.length === 1 ? `${first.title}, ${when(first, now, spec)}` : t('trendPage.marks_count', { count: g.marks.length });
                return (
                    <Popover key={first.id} onOpenChange={open => { if (!open) onPoint(null); }}>
                        <PopoverTrigger asChild>
                            <button type="button" aria-label={title} title={title} style={{ left: g.x, width: g.width }}
                                onPointerEnter={() => onPoint(first)} onPointerLeave={() => onPoint(null)}
                                className="absolute inset-y-0 flex items-center rounded-sm outline-hidden focus-visible:ring-2 focus-visible:ring-ring">
                                <span className={cn('h-2.5 w-full rounded-sm', TONES[tone], g.marks.length > 1 && 'border border-foreground')} />
                            </button>
                        </PopoverTrigger>
                        <PopoverContent align="start" className="max-h-80 w-80 overflow-y-auto p-0">
                            <ul className="divide-y">
                                {g.marks.slice(0, 50).map(m => (
                                    <li key={m.id} className="flex gap-3 p-3 text-sm">
                                        <span className={cn('mt-1.5 size-2.5 shrink-0 rounded-sm', TONES[m.tone])} />
                                        <div className="min-w-0 flex-1">
                                            <p className="break-words font-medium">{m.title}</p>
                                            {m.text && <p className="whitespace-pre-wrap break-words">{m.text}</p>}
                                            <p className="text-xs text-muted-foreground">{when(m, now, spec)}</p>
                                            {m.source && <p className="break-words text-xs text-muted-foreground">{m.source}</p>}
                                            {onMark && (
                                                <button type="button" className="mt-1 text-sm font-medium text-primary underline-offset-4 hover:underline max-sm:min-h-11" onClick={() => onMark(m)}>
                                                    {m.note?.editable ? t('trendPage.note_edit') : t('trendPage.go_there')}
                                                </button>
                                            )}
                                        </div>
                                    </li>
                                ))}
                            </ul>
                        </PopoverContent>
                    </Popover>
                );
            })}
        </div>
    );
}

export function when(m: Mark, now: number, spec: Pick<ChartSpec, 'tz' | 'lang'>): string {
    const from = formatInstant(m.from, spec.tz, spec.lang, 'second', now);
    if (m.to === null && !m.open) return from;
    return `${from}, ${formatSpan((m.to ?? now) - m.from, spec.lang)}`;
}
