import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Bell, MessageSquare, PlugZap } from '@/components/icons';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { PriorityMark, type PriorityLevel } from '@/components/ui/priority-mark';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';
import { MarkSign } from '../MarkSign';
import { grouped, when } from './marks';
import type { ChartSpec, Scene } from './scene';
import type { Mark } from './types';

const ICONS = { alarm: Bell, outage: PlugZap, note: MessageSquare } as const;
const TONES: Record<Mark['tone'], string> = {
    critical: 'bg-signal-critical', warning: 'bg-signal-warning', info: 'bg-signal-info', neutral: 'bg-signal-neutral',
};
const RANK: Mark['tone'][] = ['critical', 'warning', 'info', 'neutral'];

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
                const urgent = kind === 'alarm' ? Math.min(...g.marks.map(m => severityPriority(m.severity))) as PriorityLevel : null;
                // Beside its priority, how long an alarm lasted: when there is room for it.
                const bar = !urgent || g.width >= 24, many = g.marks.length > 1;
                const title = !many ? `${first.title}, ${when(first, now, spec)}` : t('trendPage.marks_count', { count: g.marks.length });
                return (
                    <Popover key={first.id} onOpenChange={open => { if (!open) onPoint(null); }}>
                        <PopoverTrigger asChild>
                            <button type="button" aria-label={title} title={title} style={{ left: g.x, width: g.width }}
                                onPointerEnter={() => onPoint(first)} onPointerLeave={() => onPoint(null)}
                                className="absolute inset-y-0 flex items-center gap-0.5 rounded-sm outline-hidden focus-visible:ring-2 focus-visible:ring-ring">
                                {urgent && <PriorityMark level={urgent} className={cn('size-4', !bar && 'mx-auto', !bar && many && 'rounded-sm ring-1 ring-foreground')} />}
                                {bar && <span className={cn('h-2.5 min-w-0 flex-1 rounded-sm', TONES[tone], many && 'border border-foreground')} />}
                            </button>
                        </PopoverTrigger>
                        <PopoverContent align="start" className="max-h-80 w-80 overflow-y-auto p-0">
                            <ul className="divide-y">
                                {g.marks.slice(0, 50).map(m => (
                                    <li key={m.id} className="flex gap-3 p-3 text-sm">
                                        <MarkSign mark={m} className="mt-px" />
                                        <div className="min-w-0 flex-1">
                                            <p className="break-words font-medium">{m.title}</p>
                                            {m.text && <p className="whitespace-pre-wrap break-words">{m.text}</p>}
                                            <p className="text-xs text-muted-foreground">{when(m, now, spec)}</p>
                                            {m.source && <p className="break-words text-xs text-muted-foreground">{m.source}</p>}
                                            {onMark && (
                                                <button type="button" className="mt-1 text-sm font-medium text-primary underline-offset-4 hover:underline max-sm:min-h-11 pointer-coarse:min-h-11" onClick={() => onMark(m)}>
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
