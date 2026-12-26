import { useMemo, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertCircle, Loader2, Plus, X } from '@/components/icons';
import { tagReference, type TestResult } from '@/api/calc';
import { formatApiError } from '@/lib/api-error-handler';
import {
    buildCalcExpression, buildThresholdRule, CALC_RECIPES, COMPARATORS, recipeArity,
    type CalcRecipe, type CalcRecipeResult, type Comparator, type ThresholdRuleResult,
} from '@/lib/exprBuilder';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { gatewayText } from '@/lib/forecastUi';
import { numberError } from '@/lib/numbers';
import { cn } from '@/lib/utils';
import { ExpressionView } from './ExpressionView';
import { formatFigure } from './format';
import { useCalcTags } from './useCalcTags';

/** The organization's tags as the expression names them, for a plain select. */
function useTagOptions(excludeTagId?: number) {
    const tags = useCalcTags();
    return useMemo(() => {
        const count = new Map<string, number>();
        for (const tg of tags) count.set((tg.alias ?? '').toLowerCase(), (count.get((tg.alias ?? '').toLowerCase()) ?? 0) + 1);
        return tags.filter((tg) => tg.id !== excludeTagId).map((tg) => ({
            ref: tagReference(tg.alias ?? '', tg.id, (count.get((tg.alias ?? '').toLowerCase()) ?? 0) <= 1),
            label: `${tg.alias || tg.code}${tg.gateway_name ? ` (${gatewayText(tg.gateway_name)})` : ''}`,
            unit: (tg as { eu_unit?: string }).eu_unit ?? '',
        }));
    }, [tags, excludeTagId]);
}

function TagSelect({ id, value, onChange, options, label }: {
    id?: string; value: string; onChange: (v: string) => void; options: { ref: string; label: string }[]; label: string;
}) {
    const { t } = useTranslation();
    return (
        <NativeSelect id={id} className="w-full" value={value} onChange={(e) => onChange(e.target.value)} aria-label={label} data-testid="builder-tag-pick">
            <option value="">{t('exprBuilder.pick_tag')}</option>
            {options.map((o) => <option key={o.ref} value={o.ref}>{o.label}</option>)}
        </NativeSelect>
    );
}

/** What was put together, what it gives now, and the button that takes it into the editor. */
function Outcome({ expression, test, note, onApply }: {
    expression: string | null; test: (e: string) => Promise<TestResult>; note?: ReactNode; onApply: () => void;
}) {
    const { t } = useTranslation();
    const { data, error, isFetching } = useQuery({
        queryKey: ['builder-preview', expression],
        queryFn: () => test(expression as string),
        enabled: !!expression,
        retry: false,
        staleTime: 5_000,
    });
    const failed = error ? formatApiError(error).message : data?.error;
    // A valid expression whose inputs have not reported yet: not an error.
    const waiting = !!failed && /no value yet/i.test(failed);
    const now = data && (data.is_bool && data.value !== null
        ? t(data.value ? 'calcPage.result_true' : 'calcPage.result_false') : formatFigure(data.value));
    return (
        <div className="flex flex-col gap-3 border-t bg-muted/40 px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
            {expression ? (
                <div className="min-w-0 space-y-1" data-testid="builder-preview">
                    <ExpressionView expression={expression} className="block text-sm" />
                    {note && <p className="text-sm">{note}</p>}
                    <div role="status" className="flex items-center gap-1.5 text-sm">
                        {isFetching ? (
                            <span className="flex items-center gap-1.5 text-muted-foreground"><Loader2 size={16} className="animate-spin" aria-hidden /> {t('exprBuilder.testing')}</span>
                        ) : waiting ? (
                            <span className="text-muted-foreground">{t('exprBuilder.waiting')}</span>
                        ) : failed ? (
                            <span className="flex items-center gap-1.5 text-status-critical"><AlertCircle size={16} aria-hidden /> {failed}</span>
                        ) : data ? (
                            <span><span className="text-muted-foreground">{t('calcPage.preview_now')}</span> <span className="font-semibold">{now}</span></span>
                        ) : null}
                    </div>
                </div>
            ) : <p className="text-sm text-muted-foreground">{t('exprBuilder.incomplete')}</p>}
            <Button type="button" variant={expression ? 'default' : 'outline'} className="shrink-0" disabled={!expression} onClick={onApply} data-testid="builder-apply">
                {t('exprBuilder.apply')}
            </Button>
        </div>
    );
}

/**
 * Sum, average, difference of tags; energy from a power; the advance of a
 * counter: chosen, filled in, previewed on the live values, then written
 * into the expression editor, where it can still be changed by hand.
 */
export function CalcBuilder({ test, excludeTagId, onApply }: {
    test: (e: string) => Promise<TestResult>;
    excludeTagId?: number;
    onApply: (r: CalcRecipeResult) => void;
}) {
    const { t } = useTranslation();
    const options = useTagOptions(excludeTagId);
    const [recipe, setRecipe] = useState<CalcRecipe>('sum');
    const [refs, setRefs] = useState<string[]>(['', '']);
    const [win, setWindow] = useState('1h');
    const [counterMax, setCounterMax] = useState('');
    const [min, max] = recipeArity(recipe);
    const pick = (r: CalcRecipe) => {
        setRecipe(r);
        const [lo] = recipeArity(r);
        setRefs((prev) => {
            const next = prev.slice(0, Math.max(lo, Math.min(prev.length, recipeArity(r)[1])));
            while (next.length < lo) next.push('');
            return next;
        });
        if (r === 'energy') setWindow('15m');
        if (r === 'counter') setWindow('1h');
    };
    const result = buildCalcExpression(recipe, { refs, window: win, counterMax });
    const windowed = recipe === 'energy' || recipe === 'counter';

    return (
        <div className="overflow-hidden rounded-md border" data-testid="calc-builder">
            <div className="grid sm:grid-cols-[13rem_minmax(0,1fr)]">
                <div className="divide-y border-b sm:border-b-0 sm:border-r" role="radiogroup" aria-label={t('exprBuilder.recipe')}>
                    {CALC_RECIPES.map((r) => (
                        <button key={r} type="button" role="radio" aria-checked={recipe === r} onClick={() => pick(r)} data-testid={`recipe-${r}`}
                            className={cn('block w-full border-l-[3px] px-3 py-2 text-left text-sm transition-colors focus-visible:-outline-offset-2',
                                recipe === r ? 'border-l-primary bg-primary/8' : 'border-l-transparent hover:bg-accent')}>
                            <span className="block font-medium">{t(`exprBuilder.recipe_${r}`)}</span>
                            <span className="block text-xs text-muted-foreground">{t(`exprBuilder.recipe_${r}_desc`)}</span>
                        </button>
                    ))}
                </div>
                <div className="grid content-start gap-3 p-4">
                    {refs.map((ref, i) => {
                        const name = recipe === 'difference' ? t(i === 0 ? 'exprBuilder.minuend' : 'exprBuilder.subtrahend')
                            : recipe === 'energy' ? t('exprBuilder.power_tag')
                                : recipe === 'counter' ? t('exprBuilder.counter_tag')
                                    : t('exprBuilder.tag_n', { n: i + 1 });
                        return (
                            <Field key={i} label={name} htmlFor={`builder-tag-${i}`}>
                                <div className="flex items-center gap-1">
                                    <TagSelect id={`builder-tag-${i}`} value={ref} options={options} label={t('exprBuilder.tag_n', { n: i + 1 })}
                                        onChange={(v) => setRefs((r) => r.map((x, j) => (j === i ? v : x)))} />
                                    {refs.length > min && (
                                        <IconButton icon={X} label={t('exprBuilder.remove_tag')}
                                            onClick={() => setRefs((r) => r.filter((_, j) => j !== i))} />
                                    )}
                                </div>
                            </Field>
                        );
                    })}
                    {refs.length < max && (
                        <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => setRefs((r) => [...r, ''])}>
                            <Plus size={16} aria-hidden /> {t('exprBuilder.add_tag')}
                        </Button>
                    )}
                    {windowed && (
                        <Field label={t('exprBuilder.window')} htmlFor="builder-window"
                            hint={t(recipe === 'energy' ? 'exprBuilder.window_energy_hint' : 'exprBuilder.window_counter_hint')}>
                            <Input id="builder-window" className="w-32" value={win} onChange={(e) => setWindow(e.target.value)} placeholder="15m" />
                        </Field>
                    )}
                    {recipe === 'counter' && (
                        <Field label={t('exprBuilder.counter_max')} optional htmlFor="builder-max" hint={t('exprBuilder.counter_max_hint')}>
                            <Input id="builder-max" className="w-40" value={counterMax} onChange={(e) => setCounterMax(e.target.value)} placeholder="65535" inputMode="numeric" />
                        </Field>
                    )}
                </div>
            </div>
            <Outcome expression={result?.expression ?? null} test={test} onApply={() => result && onApply(result)} />
        </div>
    );
}

/**
 * "This tag above that value for this long", with an optional dead band:
 * the condition, the delay and the clearing condition of a rule, previewed
 * on the live values.
 */
export function RuleBuilder({ test, onApply }: {
    test: (e: string) => Promise<TestResult>;
    onApply: (r: ThresholdRuleResult) => void;
}) {
    const { t } = useTranslation();
    const options = useTagOptions();
    const [ref, setRef] = useState('');
    const [op, setOp] = useState<Comparator>('>');
    const [threshold, setThreshold] = useState('');
    const [duration, setDuration] = useState('5m');
    const [hysteresis, setHysteresis] = useState('');
    const result = buildThresholdRule({ ref, op, threshold, duration, hysteresis });
    const unit = options.find((o) => o.ref === ref)?.unit;

    return (
        <div className="overflow-hidden rounded-md border" data-testid="rule-builder">
            <div className="grid gap-x-3 gap-y-4 p-4 sm:grid-cols-6">
                <Field className="sm:col-span-6" label={t('exprBuilder.rule_tag')} htmlFor="builder-tag">
                    <TagSelect id="builder-tag" value={ref} onChange={setRef} options={options} label={t('exprBuilder.rule_tag')} />
                </Field>
                <Field className="sm:col-span-2" label={t('exprBuilder.rule_op')} htmlFor="builder-op">
                    <NativeSelect id="builder-op" className="w-full" value={op} onChange={(e) => setOp(e.target.value as Comparator)}>
                        {COMPARATORS.map((c) => <option key={c} value={c}>{t(`exprBuilder.op_${{ '>': 'gt', '>=': 'ge', '<': 'lt', '<=': 'le' }[c]}`)}</option>)}
                    </NativeSelect>
                </Field>
                <Field className="sm:col-span-2" label={`${t('exprBuilder.threshold')}${unit ? ` (${unit})` : ''}`} htmlFor="builder-threshold" error={numberError(t, threshold)}>
                    <Input id="builder-threshold" data-testid="builder-threshold" value={threshold} onChange={(e) => setThreshold(e.target.value)} inputMode="decimal" placeholder="80" />
                </Field>
                <Field className="sm:col-span-2" label={t('exprBuilder.duration')} htmlFor="builder-duration" hint={t('exprBuilder.duration_hint')}>
                    <Input id="builder-duration" data-testid="builder-duration" value={duration} onChange={(e) => setDuration(e.target.value)} placeholder="5m" />
                </Field>
                <Field className="sm:col-span-6" label={`${t('exprBuilder.hysteresis')}${unit ? ` (${unit})` : ''}`} optional htmlFor="builder-hyst" hint={t('exprBuilder.hysteresis_hint')} error={numberError(t, hysteresis)}>
                    <Input id="builder-hyst" className="sm:w-40" value={hysteresis} onChange={(e) => setHysteresis(e.target.value)} inputMode="decimal" placeholder="2" />
                </Field>
            </div>
            <Outcome expression={result?.condition ?? null} test={test} onApply={() => result && onApply(result)}
                note={result && (
                    <>
                        {result.forText === '0' ? t('exprBuilder.fires_at_once') : t('exprBuilder.fires_after', { duration: result.forText })}
                        {result.clearCondition && <> {t('exprBuilder.clears_at')} <ExpressionView expression={result.clearCondition} />.</>}
                    </>
                )} />
        </div>
    );
}
