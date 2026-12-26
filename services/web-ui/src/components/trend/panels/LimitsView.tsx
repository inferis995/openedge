import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { HistoryLimit } from '@/api/history';
import { Plus, SlidersHorizontal, X } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { formatDuration, formatLocale, formatNumber, isState, readNumber, valueDecimals, withUnit } from '@/lib/historyFormat';
import { decimalsIn } from '@/lib/storageSettings';
import { BOX } from './box';
import { PenName } from './PenName';
import type { ViewProps } from './StatsView';

export type TypedLimits = Record<number, HistoryLimit[]>;

/** Marks the limits typed here among those of the alarms, in what the server gives back. */
const TYPED = 'typed:';
/** Of a tag, as the server takes them. */
const MOST = 20;

/** For how long and how many times each tag went beyond a threshold. */
export function LimitsView({ report, color, limits, onLimitsChange }: ViewProps & {
    limits: TypedLimits;
    onLimitsChange: (l: TypedLimits) => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const rows = report.tags.flatMap((a) => (a.limits ?? []).map((l) => ({ a, l })));
    const measures = report.tags.filter((a) => !isState(a));

    const remove = (id: number, name: string) => onLimitsChange({ ...limits, [id]: (limits[id] ?? []).filter((l) => l.name !== name) });
    return (
        <div className="grid gap-4">
            {rows.length === 0 ? (
                <EmptyState icon={SlidersHorizontal} title={t('historyTools.analysis.limits.none')} description={t('historyTools.analysis.limits.none_help')} className="py-6" />
            ) : (
                <div className={BOX}>
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('historyTools.analysis.tag')}</TableHead>
                                <TableHead>{t('historyTools.analysis.limits.limit')}</TableHead>
                                <TableHead className="text-right">{t('historyTools.analysis.limits.beyond')}</TableHead>
                                <TableHead className="text-right">{t('historyTools.analysis.percent')}</TableHead>
                                <TableHead className="text-right">{t('historyTools.analysis.times')}</TableHead>
                                <TableHead className="text-right">{t('historyTools.analysis.longest')}</TableHead>
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {rows.map(({ a, l }) => {
                                const typed = l.name.startsWith(TYPED);
                                const value = withUnit(formatNumber(l.value, Math.max(valueDecimals(a), decimalsIn(l.value)), lang), a.unit);
                                return (
                                    <TableRow key={`${a.id}-${l.name}-${l.value}`}>
                                        <TableCell className="max-w-64"><PenName tag={a} color={color(a.id)} unit={false} /></TableCell>
                                        <TableCell>
                                            {t(`historyTools.analysis.limits.${l.above ? 'above' : 'below'}`, { value })}
                                            <span className="ml-2 text-muted-foreground">
                                                {typed ? t('historyTools.analysis.limits.typed') : t(`historyTools.analysis.limits.alarm.${l.name}`, { defaultValue: l.name })}
                                            </span>
                                        </TableCell>
                                        <TableCell className="text-right tabular-nums">{formatDuration(l.seconds, lang)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{l.percent.toLocaleString(formatLocale(lang), { maximumFractionDigits: 1 })}%</TableCell>
                                        <TableCell className="text-right tabular-nums">{formatNumber(l.times, 0, lang)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{formatDuration(l.longest_seconds, lang)}</TableCell>
                                        <TableCell className="w-12 py-1 text-right">
                                            {typed && <IconButton icon={X} size="sm" label={t('historyTools.analysis.limits.remove', { value, name: a.name })} onClick={() => remove(a.id, l.name)} />}
                                        </TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </div>
            )}
            {measures.length > 0 && (
                <NewLimit tags={measures} onAdd={(id, l) => {
                    const had = (limits[id] ?? []).filter((x) => x.value !== l.value || x.above !== l.above);
                    onLimitsChange({ ...limits, [id]: [...had, l].slice(-MOST) });
                }} />
            )}
        </div>
    );
}

function NewLimit({ tags, onAdd }: { tags: ViewProps['report']['tags']; onAdd: (id: number, l: HistoryLimit) => void }) {
    const { t } = useTranslation();
    const [chosen, setChosen] = useState<number | null>(null);
    const [above, setAbove] = useState(true);
    const [text, setText] = useState('');
    const [wrong, setWrong] = useState(false);
    const tag = tags.find((a) => a.id === chosen) ?? tags[0];
    const add = (e: FormEvent) => {
        e.preventDefault();
        const value = readNumber(text);
        setWrong(value === null);
        if (value === null) return;
        onAdd(tag.id, { name: `${TYPED}${above ? 'above' : 'below'}:${value}`, value, above });
        setText('');
    };
    return (
        <form onSubmit={add} className="flex flex-wrap items-start gap-3" aria-label={t('historyTools.analysis.limits.add')}>
            <Field label={t('historyTools.analysis.limits.of')} htmlFor="limit-tag" className="max-sm:w-full">
                <NativeSelect id="limit-tag" value={tag.id} onChange={(e) => setChosen(Number(e.target.value))} className="w-full sm:w-56">
                    {tags.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                </NativeSelect>
            </Field>
            <Field label={t('historyTools.analysis.limits.when')}>
                <Segmented label={t('historyTools.analysis.limits.when')} value={above ? 'above' : 'below'} onValueChange={(v) => setAbove(v === 'above')}
                    options={[{ value: 'above', label: t('historyTools.analysis.limits.is_above') }, { value: 'below', label: t('historyTools.analysis.limits.is_below') }]} />
            </Field>
            <Field label={tag.unit ? t('historyTools.analysis.limits.value_in', { unit: tag.unit }) : t('historyTools.analysis.limits.value')} htmlFor="limit-value"
                error={wrong ? t('historyTools.analysis.limits.not_number') : undefined}>
                <Input id="limit-value" value={text} onChange={(e) => { setText(e.target.value); setWrong(false); }} inputMode="decimal" autoComplete="off" className="w-32" aria-invalid={wrong} />
            </Field>
            <Button type="submit" variant="outline" className="mt-[1.625rem] max-sm:mt-0"><Plus size={16} aria-hidden /> {t('historyTools.analysis.limits.add')}</Button>
        </form>
    );
}
