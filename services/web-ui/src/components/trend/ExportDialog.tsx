import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { historyApi, type HistoryFunction, type HistoryTag } from '@/api/history';
import { TagChips } from '@/components/history/TagChips';
import { AlertTriangle, CheckCircle, ChevronDown, Download, Info, Loader2 } from '@/components/icons';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { useCanExport } from '@/hooks/useCanExport';
import { formatApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { historyError } from '@/lib/historyErrors';
import {
    buildExport, estimateRows, exportProblem, hasCharts, loadChoice, MAX_ROWS, periodBounds, saveChoice, usefulIntervals, waysToFit,
    type ExportChoice, type ExportProblem,
} from '@/lib/historyExport';
import { formatInstant, formatNumber, periodWords, zoneDiffers } from '@/lib/historyFormat';
import { cn } from '@/lib/utils';

export interface ExportDialogProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    tags: Pick<HistoryTag, 'id' | 'name' | 'path' | 'unit' | 'data_type'>[];
    /** Epoch ms, or what the API understands (now-8h, today). */
    period: { start: number | string; end: number | string };
    tz: string;
}

/** Exports the history of some tags to CSV or Excel, as the server makes it. */
export function ExportDialog({ open, onOpenChange, ...rest }: ExportDialogProps) {
    const { t } = useTranslation();
    const allowed = useCanExport();
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            {/* The focus stays on the dialog: its first button would take a tag away. */}
            <DialogContent className="max-w-2xl focus-visible:outline-none" onOpenAutoFocus={(e) => { e.preventDefault(); (e.currentTarget as HTMLElement).focus(); }}>
                <DialogHeader>
                    <DialogTitle>{t('historyTools.export.title')}</DialogTitle>
                    <DialogDescription>{t('historyTools.export.subtitle')}</DialogDescription>
                </DialogHeader>
                {allowed
                    ? <ExportForm {...rest} onClose={() => onOpenChange(false)} />
                    : <Alert variant="info"><Info aria-hidden /><AlertDescription>{t('historyTools.export.not_allowed')}</AlertDescription></Alert>}
            </DialogContent>
        </Dialog>
    );
}

/** Asked the most; the others are behind "other functions". */
const COMMON: HistoryFunction[] = ['average', 'min', 'max', 'last', 'increase', 'integral'];
const OTHERS: HistoryFunction[] = ['first', 'delta', 'range', 'stddev', 'count', 'percent_good', 'sample_average'];

/** How many good readings each tag has in the period, which is about how many rows they make. */
async function countReadings(ids: number[], start: number | string, end: number | string, signal: AbortSignal): Promise<number[]> {
    const out: number[] = [];
    for (let i = 0; i < ids.length; i += 50) {
        const a = await historyApi.query({ tag_ids: ids.slice(i, i + 50), start, end, mode: 'interval', interval: '1y', functions: ['count'] }, signal);
        out.push(...a.series.map((s) => (s.columns.count ?? []).reduce<number>((n, v) => n + (v ?? 0), 0)));
    }
    return out;
}

function ExportForm({ tags: given, period: asked, tz, onClose }: Omit<ExportDialogProps, 'open' | 'onOpenChange'> & { onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const [now] = useState(() => Date.now());
    const [removed, setRemoved] = useState<ReadonlySet<number>>(new Set());
    // A shorter period, when the whole one did not fit in a file.
    const [shorter, setShorter] = useState<{ from: number; to: number } | null>(null);
    const period = shorter ? { start: shorter.from, end: shorter.to } : asked;
    const bounds = shorter ?? periodBounds(asked, now, tz);
    const span = bounds ? bounds.to - bounds.from : 86400e3;
    const [choice, setChoice] = useState<ExportChoice>(() => loadChoice(lang, span));
    const [more, setMore] = useState(() => choice.functions.some((f) => OTHERS.includes(f)));
    const stop = useRef<AbortController | null>(null);

    const tags = given.filter((g) => !removed.has(g.id));
    const ids = tags.map((g) => g.id);
    const n = (v: number) => formatNumber(v, 0, lang);

    const run = useMutation({
        mutationFn: async (c: ExportChoice) => {
            const controller = new AbortController();
            stop.current = controller;
            saveChoice(c);
            const file = await historyApi.export(buildExport(c, ids, period, tz, lang), controller.signal);
            if (controller.signal.aborted) throw new Error('aborted');
            saveBlob(file.blob, file.name);
            return { name: file.name, rows: file.rows };
        },
        retry: false,
    });
    const change = (c: Partial<ExportChoice>) => {
        run.reset();
        setChoice((v) => ({ ...v, ...c }));
    };
    const cancel = () => {
        stop.current?.abort();
        run.reset();
    };
    // The dialog was closed: nobody is waiting for the file any more.
    useEffect(() => () => stop.current?.abort(), []);
    // On a phone the form is longer than the screen, and what the server answered is at its end.
    const answer = useRef<HTMLDivElement>(null);
    const answered = run.error ?? run.data;
    useEffect(() => {
        if (answered) answer.current?.scrollIntoView?.({ block: 'center' });
    }, [answered]);

    const count = useQuery({
        queryKey: ['history', 'count', ids, period.start, period.end],
        queryFn: ({ signal }) => countReadings(ids, period.start, period.end, signal),
        enabled: choice.content === 'readings' && ids.length > 0,
        staleTime: 60_000,
        retry: false,
    });
    const rows = estimateRows(choice, ids.length, span, count.data);
    const most = MAX_ROWS[choice.format];

    const problem: ExportProblem | null = run.error ? exportProblem(run.error)
        : rows !== undefined && rows > most && !run.isPending ? { kind: 'too_big', rows, max: most } : null;
    const values = choice.content === 'values';
    const states = tags.some((g) => g.data_type === 'BOOL' || g.data_type === 'INT' || g.data_type === 'DINT');
    const ready = ids.length > 0 && (!values || choice.functions.length > 0);

    const toggle = (f: HistoryFunction, on: boolean) =>
        change({ functions: on ? [...choice.functions, f] : choice.functions.filter((x) => x !== f) });
    const functionBox = (f: HistoryFunction) => (
        <label key={f} className="flex cursor-pointer gap-2.5 py-1.5 max-sm:py-2">
            <Checkbox className="mt-0.5" checked={choice.functions.includes(f)} onCheckedChange={(on) => toggle(f, on)} />
            <span className="grid gap-0.5">
                <span className="text-sm">{t(`historyTools.function.${f}.name`)}</span>
                <span className="text-xs text-muted-foreground">{t(`historyTools.function.${f}.help`)}</span>
            </span>
        </label>
    );
    const content = (id: ExportChoice['content']) => (
        <label className={cn('flex cursor-pointer gap-3 rounded-md border p-3', choice.content === id ? 'border-primary bg-primary/5' : 'hover:bg-accent')}>
            <input type="radio" name="export-content" className="mt-0.5" checked={choice.content === id} onChange={() => change({ content: id })} />
            <span className="grid gap-0.5">
                <span className="text-sm font-medium">{t(`historyTools.export.${id}`)}</span>
                <span className="text-xs text-muted-foreground">{t(`historyTools.export.${id}_help`)}</span>
            </span>
        </label>
    );

    return (
        <form className="grid gap-5" onSubmit={(e) => { e.preventDefault(); if (ready && !run.isPending) run.mutate(choice); }}>
            <fieldset disabled={run.isPending} className="grid gap-5 disabled:opacity-60">
                <Section title={t('historyTools.export.tags', { count: ids.length })}>
                    <TagChips tags={tags} removeLabel={(name) => t('historyTools.export.remove_tag', { name })}
                        onRemove={tags.length > 1 ? (id) => { run.reset(); setRemoved(new Set([...removed, id])); } : undefined} />
                </Section>

                <Section title={t('historyTools.period.title')}>
                    <p className="text-sm first-letter:capitalize">
                        {bounds ? periodWords(bounds, tz, lang, t) : `${asked.start}, ${asked.end}`}
                        {zoneDiffers(tz, now) && <span className="text-muted-foreground">, {t('historyTools.period.zone_short', { zone: tz })}</span>}
                    </p>
                </Section>

                <Section title={t('historyTools.export.content')}>
                    <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label={t('historyTools.export.content')}>
                        {content('readings')}
                        {content('values')}
                    </div>
                    {values && (
                        <div className="mt-4 grid gap-4">
                            <Field label={t('historyTools.export.interval')} htmlFor="export-interval">
                                <NativeSelect id="export-interval" value={choice.interval} onChange={(e) => change({ interval: e.target.value })} className="w-full sm:w-56">
                                    {usefulIntervals(span, 100_000, choice.interval).map((iv) => <option key={iv} value={iv}>{t(`historyTools.interval.${iv}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <div role="group" aria-label={t('historyTools.export.functions')}>
                                <p className="mb-1 text-sm font-medium">{t('historyTools.export.functions')}</p>
                                <div className="grid gap-x-6 sm:grid-cols-2">
                                    {COMMON.map(functionBox)}
                                    {more && OTHERS.map(functionBox)}
                                </div>
                                {!more && (
                                    <Button type="button" variant="ghost" size="sm" className="-ml-3 mt-1" onClick={() => setMore(true)}>
                                        {t('historyTools.export.more_functions')} <ChevronDown size={16} aria-hidden />
                                    </Button>
                                )}
                                {choice.functions.length === 0 && (
                                    <p role="alert" className="mt-1 text-xs font-medium text-status-critical">{t('historyTools.export.no_function')}</p>
                                )}
                            </div>
                        </div>
                    )}
                </Section>

                <Section title={t('historyTools.export.file')}>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('historyTools.export.format')} hint={t(`historyTools.export.${hasCharts(choice, rows) ? 'xlsx_charts' : choice.format}_help`)}>
                            <Segmented label={t('historyTools.export.format')} value={choice.format} onValueChange={(format) => change({ format })}
                                options={[{ value: 'xlsx', label: 'Excel' }, { value: 'csv', label: 'CSV' }]} />
                        </Field>
                        <Field label={t('historyTools.export.layout')} hint={t(`historyTools.export.${choice.layout[choice.content]}_help`)}>
                            <Segmented label={t('historyTools.export.layout')} value={choice.layout[choice.content]}
                                onValueChange={(l) => change({ layout: { ...choice.layout, [choice.content]: l } })}
                                options={[{ value: 'wide', label: t('historyTools.export.wide') }, { value: 'long', label: t('historyTools.export.long') }]} />
                        </Field>
                        {choice.format === 'csv' && (
                            <Field label={t('historyTools.export.csv')} hint={t(`historyTools.export.csv_${choice.csv}_help`)}>
                                <Segmented label={t('historyTools.export.csv')} value={choice.csv} onValueChange={(csv) => change({ csv })}
                                    options={[{ value: 'it', label: t('historyTools.export.csv_it') }, { value: 'international', label: t('historyTools.export.csv_international') }]} />
                            </Field>
                        )}
                        {states && (
                            <label className="flex cursor-pointer items-start gap-3 self-start sm:pt-1">
                                <Switch checked={choice.labels} onCheckedChange={(labels) => change({ labels })} aria-label={t('historyTools.export.labels')} />
                                <span className="grid gap-0.5">
                                    <span className="text-sm font-medium">{t('historyTools.export.labels')}</span>
                                    <span className="text-xs text-muted-foreground">{t('historyTools.export.labels_help')}</span>
                                </span>
                            </label>
                        )}
                    </div>
                </Section>
            </fieldset>

            <div ref={answer} className="empty:hidden">
                {problem && bounds && (
                    <Problem problem={problem} choice={choice} bounds={bounds} tags={ids.length} tz={tz} names={given}
                        onChange={change}
                        onShorter={(p) => { run.reset(); setShorter(p); }}
                        onRemove={(gone) => { run.reset(); setRemoved(new Set([...removed, ...gone])); }}
                        onRetry={() => run.mutate(choice)} />
                )}
                {run.data && (
                    <Alert variant="success">
                        <CheckCircle aria-hidden />
                        <AlertTitle className="break-all">{t('historyTools.export.done')}</AlertTitle>
                        <AlertDescription className="break-all">{t('historyTools.export.done_file', { name: run.data.name, rows: n(run.data.rows) })}</AlertDescription>
                    </Alert>
                )}
            </div>

            <DialogFooter className="items-center max-sm:items-stretch">
                <p className="mr-auto text-sm text-muted-foreground max-sm:order-last max-sm:mb-1" aria-live="polite">
                    {run.isPending ? t('historyTools.export.preparing')
                        : rows !== undefined ? t(`historyTools.export.${values ? 'rows' : 'rows_about'}`, { rows: n(rows) })
                            : count.isFetching ? t('historyTools.export.counting') : ''}
                </p>
                {run.isPending ? (
                    <Button type="button" variant="outline" onClick={cancel}><Loader2 size={16} className="animate-spin" aria-hidden /> {t('historyTools.export.stop')}</Button>
                ) : (
                    <>
                        <Button type="button" variant="outline" onClick={onClose}>{t(run.data ? 'common.close' : 'common.cancel')}</Button>
                        <Button type="submit" disabled={!ready}><Download size={16} aria-hidden /> {t(`historyTools.export.submit_${choice.format}`)}</Button>
                    </>
                )}
            </DialogFooter>
        </form>
    );
}

const Section = ({ title, children }: { title: string; children: ReactNode }) => (
    <section>
        <h3 className="mb-2 text-sm font-semibold">{title}</h3>
        {children}
    </section>
);

/** Why there is no file, with what would make one a click away. */
function Problem({ problem, choice, bounds, tags, names, tz, onChange, onShorter, onRemove, onRetry }: {
    problem: ExportProblem;
    choice: ExportChoice;
    bounds: { from: number; to: number };
    tags: number;
    names: ExportDialogProps['tags'];
    tz: string;
    onChange: (c: Partial<ExportChoice>) => void;
    onShorter: (p: { from: number; to: number }) => void;
    onRemove: (ids: number[]) => void;
    onRetry: () => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const action = (label: string, onClick: () => void) => <Button key={label} type="button" variant="outline" size="sm" className="h-auto min-h-8 whitespace-normal py-1 text-left" onClick={onClick}>{label}</Button>;
    let title: string, text = '';
    const actions: ReactNode[] = [];
    switch (problem.kind) {
        case 'too_big': {
            title = t('historyTools.export.too_big');
            text = t(`historyTools.export.too_big_${choice.format}`, { rows: formatNumber(problem.rows, 0, lang), max: formatNumber(problem.max, 0, lang) });
            const ways = waysToFit(choice, problem, bounds, tags);
            actions.push(action(t('historyTools.export.use_interval', { interval: t(`historyTools.each.${ways.interval}`) }), () => onChange({ content: 'values', interval: ways.interval })));
            const { period } = ways;
            if (period) actions.push(action(t('historyTools.export.use_period', { period: periodWords(period, tz, lang, t) }), () => onShorter(period)));
            if (ways.csv) actions.push(action(t('historyTools.export.use_csv'), () => onChange({ format: 'csv' })));
            break;
        }
        case 'not_kept': {
            title = t(`historyTools.export.not_kept_${choice.content}`, { since: formatInstant(problem.since, tz, lang, 'minute') });
            text = t('historyTools.export.not_kept_help', { interval: t(`historyTools.each.${problem.interval}`) });
            actions.push(action(t('historyTools.export.use_interval', { interval: t(`historyTools.each.${problem.interval}`) }), () => onChange({ content: 'values', interval: problem.interval })));
            const rest = { from: problem.since, to: bounds.to };
            if (rest.to > rest.from) actions.push(action(t('historyTools.export.use_period', { period: periodWords(rest, tz, lang, t) }), () => onShorter(rest)));
            break;
        }
        case 'too_many_intervals': {
            title = t('historyTools.export.too_many_intervals');
            const { interval } = waysToFit(choice, { rows: 0, max: 100_000 }, bounds, tags);
            actions.push(action(t('historyTools.export.use_interval', { interval: t(`historyTools.each.${interval}`) }), () => onChange({ interval })));
            break;
        }
        case 'busy':
            title = t('historyTools.export.busy');
            text = t('historyTools.export.busy_help');
            actions.push(action(t('common.retry'), onRetry));
            break;
        case 'tags_not_found': {
            title = t('historyTools.export.tags_not_found');
            text = names.filter((g) => problem.ids.includes(g.id)).map((g) => g.name).join(', ');
            if (problem.ids.length > 0 && problem.ids.length < tags) actions.push(action(t('historyTools.export.remove_missing'), () => onRemove(problem.ids)));
            break;
        }
        case 'forbidden':
            title = t('historyTools.export.not_allowed');
            break;
        default:
            title = t('historyTools.export.failed');
            text = formatApiError(historyError(problem.error, t)).message;
            actions.push(action(t('common.retry'), onRetry));
    }
    return (
        <Alert variant={problem.kind === 'too_big' || problem.kind === 'not_kept' || problem.kind === 'busy' ? 'warning' : 'destructive'}>
            <AlertTriangle aria-hidden />
            <AlertTitle>{title}</AlertTitle>
            <AlertDescription>
                {text}
                {actions.length > 0 && <div className="mt-2 flex flex-wrap gap-2">{actions}</div>}
            </AlertDescription>
        </Alert>
    );
}
