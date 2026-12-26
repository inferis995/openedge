// How far: the levels of an assessment, all in one hue. Filled is reached,
// outlined is wanted and still missing.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { FrameworkScore, FRLevel, Requirements, Tally, ZoneScore } from '@/api/assessment';
import { NativeSelect } from '@/components/ui/native-select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { fmtPct, tx } from '@/lib/assessment';
import { cn } from '@/lib/utils';
import { withoutCode } from './format';

const none = <span className="font-normal text-muted-foreground">–</span>;

/** The questions with an answer: "not applicable" is one too, as in the interview's own count. */
const given = (x: Tally) => x.answered + x.na;

/** A percentage (or a figure up to `max`) as a bar; the notch is where it stood before. */
export function LevelBar({ value, max = 100, notch, className }: { value: number | null | undefined; max?: number; notch?: number | null; className?: string }) {
    const at = (v: number) => `${Math.min(100, Math.max(0, (v / max) * 100))}%`;
    return (
        <span aria-hidden className={cn('relative block h-2 w-full rounded-[2px] bg-secondary', className)}>
            {value != null && <span className="block h-full rounded-[2px] bg-chart-1" style={{ width: at(value) }} />}
            {notch != null && <span className="absolute -inset-y-1 w-0.5 -translate-x-1/2 bg-foreground" style={{ left: at(notch) }} />}
        </span>
    );
}

/** The four security levels of IEC 62443 as steps. */
function LevelSteps({ reached, wanted }: { reached: number; wanted: number }) {
    return (
        <span aria-hidden className="inline-flex gap-0.5">
            {[1, 2, 3, 4].map((n) => (
                <span key={n} className={cn('h-3.5 w-4 rounded-[2px]', n <= reached ? 'bg-chart-1' : n <= wanted ? 'border border-chart-1' : 'bg-secondary/70')} />
            ))}
        </span>
    );
}

function LevelCell({ reached, wanted, answered, applicable, strong }: { reached: number; wanted: number; answered: number; applicable: number; strong?: boolean }) {
    const { t } = useTranslation();
    if (applicable === 0) return none;
    if (answered === 0) return <span className="whitespace-nowrap text-sm font-normal text-muted-foreground">{strong ? t('asm.value.none') : <><span aria-hidden>–</span><span className="sr-only">{t('asm.value.none')}</span></>}</span>;
    const below = reached < wanted;
    return (
        <span className="inline-flex items-center gap-2.5 whitespace-nowrap" title={t('asm.kpi.answered', { done: answered, total: applicable })}>
            <LevelSteps reached={reached} wanted={wanted} />
            <span className={cn(below || strong ? 'font-semibold' : 'text-muted-foreground')}>
                <span className="sr-only">{t('asm.sl_cell', { reached, wanted })}</span>
                <span aria-hidden>{reached}{below && <span className="font-normal text-muted-foreground"> / {wanted}</span>}</span>
            </span>
        </span>
    );
}

/** A zone is worth its weakest requirement group. */
function zoneLevel(z: ZoneScore): FRLevel | undefined {
    const frs = z.frs.filter((f) => f.applicable > 0);
    return frs.reduce<FRLevel | undefined>((low, f) => (!low || f.sl_achieved < low.sl_achieved ? f : low), undefined);
}

function LevelLegend() {
    const { t } = useTranslation();
    return (
        <div className="flex flex-wrap items-center gap-x-5 gap-y-1.5 text-xs text-muted-foreground">
            <span className="inline-flex items-center gap-1.5"><span aria-hidden className="h-3 w-3.5 rounded-[2px] bg-chart-1" />{t('asm.sl_achieved')}</span>
            <span className="inline-flex items-center gap-1.5"><span aria-hidden className="h-3 w-3.5 rounded-[2px] border border-chart-1" />{t('asm.sl_missing')}</span>
            <span className="max-w-[80ch] basis-full">{t('asm.sl_help')}</span>
        </div>
    );
}

/** The level wanted and the level reached, per requirement group and zone (IEC 62443-3-3). */
export function ZoneLevelsTable({ zones }: { zones: ZoneScore[] }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const [picked, setPicked] = useState(zones[0].zone_id);
    const one = zones.find((z) => z.zone_id === picked) ?? zones[0];
    const answered = (z: ZoneScore) => z.frs.reduce((s, f) => s + given(f), 0);
    const applicable = (z: ZoneScore) => z.frs.reduce((s, f) => s + f.applicable, 0);
    return (
        <div className="@container space-y-3">
            <div className="hidden overflow-hidden rounded-lg border bg-card @xl:block">
                <Table aria-label={t('asm.sl_chart')}>
                    <TableHeader><TableRow>
                        <TableHead className="w-10" /><TableHead className="min-w-48">{t('asm.fr')}</TableHead>
                        {zones.map((z) => (
                            <TableHead key={z.zone_id} className="py-2 align-bottom">
                                <span className="block text-foreground">{z.name}</span>
                                <span className="block whitespace-nowrap font-normal">{t('asm.sl_wanted_short', { sl: z.sl_target })}</span>
                            </TableHead>
                        ))}
                    </TableRow></TableHeader>
                    <TableBody>
                        <TableRow className="bg-muted/40">
                            <TableCell colSpan={2} className="font-semibold">{t('asm.zone_level')}</TableCell>
                            {zones.map((z) => (
                                <TableCell key={z.zone_id}><LevelCell strong reached={zoneLevel(z)?.sl_achieved ?? 0} wanted={z.sl_target} answered={answered(z)} applicable={applicable(z)} /></TableCell>
                            ))}
                        </TableRow>
                        {zones[0].frs.map((f, i) => (
                            <TableRow key={f.fr}>
                                <TableCell className="text-muted-foreground">{f.fr}</TableCell>
                                <TableCell>{withoutCode(tx(f.name, lang))}</TableCell>
                                {zones.map((z) => {
                                    const x = z.frs[i];
                                    return <TableCell key={z.zone_id}>{x ? <LevelCell reached={x.sl_achieved} wanted={x.sl_target} answered={given(x)} applicable={x.applicable} /> : none}</TableCell>;
                                })}
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            <div className="space-y-3 @xl:hidden">
                {zones.length > 1 && (
                    <NativeSelect className="w-full" aria-label={t('asm.zone')} value={one.zone_id} onChange={(e) => setPicked(Number(e.target.value))}>
                        {zones.map((z) => <option key={z.zone_id} value={z.zone_id}>{z.name}, {t('asm.sl_wanted', { sl: z.sl_target })}</option>)}
                    </NativeSelect>
                )}
                <ul className="divide-y rounded-lg border bg-card">
                    <li className="flex items-center justify-between gap-3 px-4 py-3 font-semibold">
                        {zones.length > 1 ? t('asm.zone_level') : one.name}
                        <LevelCell strong reached={zoneLevel(one)?.sl_achieved ?? 0} wanted={one.sl_target} answered={answered(one)} applicable={applicable(one)} />
                    </li>
                    {one.frs.map((f) => (
                        <li key={f.fr} className="flex items-center justify-between gap-3 px-4 py-2.5 text-sm">
                            <span className="min-w-0">{withoutCode(tx(f.name, lang))}</span>
                            <LevelCell reached={f.sl_achieved} wanted={f.sl_target} answered={given(f)} applicable={f.applicable} />
                        </li>
                    ))}
                </ul>
            </div>
            <LevelLegend />
        </div>
    );
}

/** Compliance and maturity per domain, in the order of the framework. */
export function DomainTable({ framework: f }: { framework: FrameworkScore }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    return (
        <>
            <div className="overflow-hidden rounded-lg border bg-card max-sm:hidden">
                <Table aria-label={t('asm.domain_chart')}>
                    <TableHeader><TableRow>
                        <TableHead>{t('asm.domain')}</TableHead><TableHead className="w-[30%]" aria-label={t('asm.kpi.compliance')} /><TableHead className="text-right">{t('asm.kpi.compliance')}</TableHead>
                        <TableHead className="text-right">{t('asm.kpi.maturity')}</TableHead><TableHead className="text-right">{t('asm.answered')}</TableHead>
                    </TableRow></TableHeader>
                    <TableBody>{f.domains.map((d) => (
                        <TableRow key={d.key}>
                            <TableCell>{tx(d.name, lang)}</TableCell>
                            <TableCell><LevelBar value={d.compliance} /></TableCell>
                            <TableCell className="whitespace-nowrap text-right font-semibold">{d.compliance == null ? none : <>{fmtPct(d.compliance, lang)}<span className="font-normal text-muted-foreground"> %</span></>}</TableCell>
                            <TableCell className="whitespace-nowrap text-right">{d.maturity == null ? none : <>{fmtPct(d.maturity, lang)}<span className="text-muted-foreground"> / 5</span></>}</TableCell>
                            <TableCell className={cn('whitespace-nowrap text-right', given(d) >= d.applicable && 'text-muted-foreground')}>{given(d)} / {d.applicable}</TableCell>
                        </TableRow>
                    ))}</TableBody>
                </Table>
            </div>
            <ul className="divide-y rounded-lg border bg-card sm:hidden">{f.domains.map((d) => (
                <li key={d.key} className="px-4 py-3">
                    <div className="flex items-baseline justify-between gap-3 text-sm">
                        <span className="min-w-0">{tx(d.name, lang)}</span>
                        <span className="shrink-0 font-semibold">{d.compliance == null ? none : <>{fmtPct(d.compliance, lang)}<span className="font-normal text-muted-foreground"> %</span></>}</span>
                    </div>
                    <LevelBar value={d.compliance} className="mt-1.5" />
                    <p className="mt-1 text-xs text-muted-foreground">{t('asm.domain_line', { maturity: fmtPct(d.maturity, lang), done: given(d), total: d.applicable })}</p>
                </li>
            ))}</ul>
        </>
    );
}

const PARTS: { k: keyof Omit<Requirements, 'total'>; fill: string }[] = [
    { k: 'met', fill: 'bg-chart-1' },
    { k: 'partial', fill: 'bg-chart-1/50' },
    { k: 'not_met', fill: 'border border-chart-1' },
    { k: 'na', fill: 'bg-signal-neutral/50' },
    { k: 'open', fill: 'bg-secondary' },
];

/** The requirements of a baseline by their answer: the figure to look at, before the percentage. */
export function RequirementsMet({ r, id }: { r: Requirements; id: string }) {
    const { t } = useTranslation();
    const shown = PARTS.filter((p) => r[p.k] > 0 || p.k === 'met');
    return (
        <div className="space-y-2.5 rounded-lg border bg-card px-4 py-3" data-testid={id}>
            <p className="font-semibold">{t('asm.requirements.met', { met: r.met, total: r.total })}</p>
            <div aria-hidden className="flex h-3 gap-0.5">
                {shown.map((p) => r[p.k] > 0 && <span key={p.k} className={cn('rounded-[2px]', p.fill)} style={{ width: `${(100 * r[p.k]) / (r.total || 1)}%` }} />)}
            </div>
            <ul className="flex flex-wrap gap-x-5 gap-y-1 text-sm">
                {shown.map((p) => (
                    <li key={p.k} className="inline-flex items-center gap-1.5">
                        <span aria-hidden className={cn('size-3 rounded-[2px]', p.fill)} /><span className="text-muted-foreground">{t(`asm.requirements.${p.k === 'met' ? 'met_short' : p.k}`)}</span> {r[p.k]}
                    </li>
                ))}
            </ul>
        </div>
    );
}
