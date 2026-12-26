import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { OEESnapshot } from '@/api/dashboard';
import { RangeBar } from '@/components/ui/range-bar';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { factorSource, formatPercent, OEE_FACTORS, OEE_REFERENCE, oeeTone, whyNoOee, worstFactor } from '@/lib/oee';
import { cn } from '@/lib/utils';
import { Factor, NoOEE, OEEFigure, OEERemarks } from './figures';

export interface OEELine {
    key: string;
    name: string;
    /** Under the name: its area, the kind of place it is. */
    detail?: ReactNode;
    o: OEESnapshot;
    /** Stands out: the total. */
    strong?: boolean;
    /** How deep it is in a tree. */
    level?: number;
}

const INDENT = ['', 'pl-5', 'pl-10'];

const Bar = ({ l, className }: { l: OEELine; className?: string }) => (
    <RangeBar value={l.o.oee} target={l.o.target ?? OEE_REFERENCE} tone={oeeTone(l.o.oee, l.o.target)} label={`OEE ${l.name}`} className={className} />
);

/**
 * The OEE of some lines: where each is, where it should be (the notch), and
 * which of the three factors holds it back. A bar stays grey on target and
 * turns amber under it; red is for alarms.
 */
export function OEETable({ lines, head, blocks }: {
    lines: OEELine[];
    /** What the first column holds, when it is not the lines alone. */
    head?: string;
    /** The room around the blocks, which have none of their own. */
    blocks?: string;
}) {
    const { t } = useTranslation();
    // One target for all is told once, under the table.
    const own = new Set(lines.map((l) => l.o.target)).size > 1;
    return (
        <div className="@container">
            {/* A table where there is room for one, blocks on a phone or beside the menu of the settings. */}
            <div className="hidden @2xl:block">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{head ?? t('oee.line')}</TableHead>
                            <TableHead className="pr-0">OEE</TableHead>
                            <TableHead className="w-[26%]" aria-hidden />
                            {OEE_FACTORS.map((f) => <TableHead key={f} className="text-right">{t(`oee.${f}`)}</TableHead>)}
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {lines.map((l) => (
                            <TableRow key={l.key}>
                                <TableCell>
                                    <div className={INDENT[l.level ?? 0]}>
                                        <p className={cn('font-medium', l.strong && 'font-semibold')}>{l.name}</p>
                                        {l.detail && <p className="text-xs text-muted-foreground">{l.detail}</p>}
                                        <OEERemarks o={l.o} />
                                    </div>
                                </TableCell>
                                {l.o.unplanned || whyNoOee(l.o) === 'not_set'
                                    ? <TableCell colSpan={5} className="text-muted-foreground"><NoOEE o={l.o} /></TableCell>
                                    : (
                                        <>
                                            <TableCell className="whitespace-nowrap pr-0"><OEEFigure value={l.o.oee} className={l.strong ? 'text-2xl' : 'text-lg'} /></TableCell>
                                            <TableCell className="text-muted-foreground">
                                                {l.o.oee === null ? <NoOEE o={l.o} /> : <Bar l={l} className={l.strong ? 'h-3' : undefined} />}
                                                {own && <Target o={l.o} className="mt-1" />}
                                            </TableCell>
                                            {OEE_FACTORS.map((f) => (
                                                <TableCell key={f} className="whitespace-nowrap text-right"><Factor value={l.o[f]} source={factorSource(l.o, f)} worst={worstFactor(l.o) === f} /></TableCell>
                                            ))}
                                        </>
                                    )}
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            <ul className={cn('divide-y @2xl:hidden', blocks)}>
                {lines.map((l) => <Block key={l.key} l={l} own={own} />)}
            </ul>
        </div>
    );
}

/** Its own target, where the lines do not share one. */
function Target({ o, className }: { o: OEESnapshot; className?: string }) {
    const { t, i18n } = useTranslation();
    if (o.target === undefined || o.oee === null) return null;
    return <p className={cn('text-xs text-muted-foreground', className)}>{t('oee.target_of', { value: formatPercent(o.target, Number.isInteger(o.target) ? 0 : 1, i18n.language) })}</p>;
}

function Block({ l, own }: { l: OEELine; own: boolean }) {
    const { t } = useTranslation();
    const why = whyNoOee(l.o);
    const worst = worstFactor(l.o);
    return (
        <li className={cn('py-3 first:pt-0 last:pb-0', INDENT[l.level ?? 0])}>
            <div className="flex items-baseline justify-between gap-3">
                <div className="min-w-0">
                    <p className={cn('font-medium', l.strong && 'text-base font-semibold')}>{l.name}</p>
                    {l.detail && <p className="text-xs text-muted-foreground">{l.detail}</p>}
                </div>
                {!why && <OEEFigure value={l.o.oee} className={l.strong ? 'text-3xl' : 'text-xl'} />}
            </div>
            {why ? <p className="mt-1 text-sm text-muted-foreground"><NoOEE o={l.o} /></p> : <Bar l={l} className="my-2.5" />}
            {own && <Target o={l.o} className="mb-1.5" />}
            {why !== 'off_shift' && why !== 'not_set' && (
                <dl className="grid grid-cols-3 gap-2 text-sm">
                    {OEE_FACTORS.map((f) => (
                        <div key={f}>
                            <dt className="truncate text-xs text-muted-foreground">{t(`oee.${f}`)}</dt>
                            <dd><Factor value={l.o[f]} source={factorSource(l.o, f)} worst={worst === f} /></dd>
                        </div>
                    ))}
                </dl>
            )}
            <OEERemarks o={l.o} className="mt-1.5" />
        </li>
    );
}
