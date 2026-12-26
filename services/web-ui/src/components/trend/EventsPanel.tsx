import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Pencil, Plus } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { formatInstant, formatSpan, NONE } from '@/lib/trendFormat';
import { cn } from '@/lib/utils';
import type { Mark } from './chart/types';
import { MarkSign } from './MarkSign';
import { BOX, BOX_LOADING } from './panels/box';

const SHOWN = 300;

/** Alarms, outages and notes of the period, newest first. */
export function EventsPanel({ marks, now, tz, loading, error, tooMany, onRetry, onGo, onNote, onAdd }: {
    marks: Mark[]; now: number; tz: string; loading: boolean; error: unknown; tooMany: boolean;
    onRetry: () => void;
    onGo: (m: Mark) => void;
    onNote: (m: Mark) => void;
    onAdd: () => void;
}) {
    const { t, i18n } = useTranslation();
    const rows = useMemo(() => [...marks].sort((a, b) => b.from - a.from), [marks]);
    const kinds = { alarm: t('trendPage.kind_alarm'), outage: t('trendPage.kind_outage'), note: t('trendPage.kind_note') };
    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-4 py-3">
            <div className="flex items-center justify-between gap-3">
                <p className="text-sm text-muted-foreground">{t(tooMany ? 'trendPage.events_too_many' : 'trendPage.events_hint')}</p>
                <Button variant="outline" size="sm" onClick={onAdd}><Plus size={16} />{t('trendPage.note_add')}</Button>
            </div>
            {error ? <ErrorState error={error} onRetry={onRetry} /> : loading ? <PageSkeleton rows={3} className={BOX_LOADING} /> : !rows.length ? (
                <p className="py-6 text-center text-sm text-muted-foreground">{t('trendPage.events_none')}</p>
            ) : (
                <div className={BOX}><Table aria-label={t('trendPage.tab_events')}>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('trendPage.col_when')}</TableHead>
                            <TableHead>{t('trendPage.col_lasted')}</TableHead>
                            <TableHead>{t('trendPage.col_kind')}</TableHead>
                            <TableHead>{t('trendPage.col_what')}</TableHead>
                            <TableHead className="w-12"><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {rows.slice(0, SHOWN).map(m => (
                            <TableRow key={m.id}>
                                <TableCell className="whitespace-nowrap py-1.5">
                                    <button type="button" className="font-medium text-primary underline-offset-4 hover:underline max-sm:min-h-11 pointer-coarse:min-h-11" title={t('trendPage.go_there')} onClick={() => onGo(m)}>
                                        {formatInstant(m.from, tz, i18n.language, 'second', now)}
                                    </button>
                                </TableCell>
                                <TableCell className={cn('whitespace-nowrap py-1.5', m.to === null && !m.open && 'text-muted-foreground')}>
                                    {m.to === null ? (m.open ? t('trendPage.still_on', { time: formatSpan(now - m.from, i18n.language) }) : NONE) : formatSpan(m.to - m.from, i18n.language)}
                                </TableCell>
                                <TableCell className="whitespace-nowrap py-1.5">
                                    <span className="flex items-center gap-1.5"><MarkSign mark={m} />{kinds[m.kind]}</span>
                                </TableCell>
                                <TableCell className="py-1.5">
                                    <div>
                                        <span className="block whitespace-pre-wrap break-words">{m.title}</span>
                                        {m.source && <span className="block text-xs text-muted-foreground">{m.source}</span>}
                                    </div>
                                </TableCell>
                                <TableCell className={cn('py-1.5', !m.note?.editable && 'max-sm:hidden!')}>
                                    {m.note?.editable && <IconButton icon={Pencil} size="sm" className="max-sm:size-11 pointer-coarse:size-11" label={t('trendPage.note_edit')} onClick={() => onNote(m)} />}
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table></div>
            )}
            {rows.length > SHOWN && <p className="text-xs text-muted-foreground">{t('trendPage.events_more', { count: rows.length - SHOWN })}</p>}
        </div>
    );
}
