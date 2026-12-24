import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { OEESnapshot } from '@/api/dashboard';
import { RangeBar } from '@/components/ui/range-bar';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { OEE_FACTORS, OEE_REFERENCE, oeeTone, whyNoOee, worstFactor } from '@/lib/oee';
import { cn } from '@/lib/utils';
import { Factor, factorSource, NoOEE, OEEFigure, OEERemarks } from './figures';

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
export function OEETable({ lines }: { lines: OEELine[] }) {
    const { t } = useTranslation();
    return (
        <>
            {/* A table where there is room for one, blocks on a phone. */}
            <div className="hidden sm:block">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('oee.line')}</TableHead>
                            <TableHead className="pr-0">OEE</TableHead>
                            <TableHead className="w-[34%]" aria-hidden />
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
                                            <TableCell className="text-muted-foreground">{l.o.oee === null ? <NoOEE o={l.o} /> : <Bar l={l} className={l.strong ? 'h-3' : undefined} />}</TableCell>
                                            {OEE_FACTORS.map((f) => (
                                                <TableCell key={f} className="text-right"><Factor value={l.o[f]} source={factorSource(l.o, f)} worst={worstFactor(l.o) === f} /></TableCell>
                                            ))}
                                        </>
                                    )}
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            <ul className="divide-y sm:hidden">
                {lines.map((l) => <Block key={l.key} l={l} />)}
            </ul>
        </>
    );
}

function Block({ l }: { l: OEELine }) {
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
