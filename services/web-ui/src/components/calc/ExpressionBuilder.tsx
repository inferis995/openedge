import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertCircle, CheckCircle2, Loader2, Plus, Wand2, X } from 'lucide-react';
import { tagsApi } from '@/api/tags';
import { tagReference, type TestResult } from '@/api/calc';
import { formatApiError } from '@/lib/api-error-handler';
import {
    buildCalcExpression, buildThresholdRule, CALC_RECIPES, COMPARATORS, recipeArity,
    type CalcRecipe, type CalcRecipeResult, type Comparator, type ThresholdRuleResult,
} from '@/lib/exprBuilder';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

const selectClass = 'h-9 w-full rounded-md border border-input bg-background px-2 text-sm';

/** The organization's tags as the expression names them, for a plain select. */
function useTagOptions(excludeTagId?: number) {
    const { data: tags = [] } = useQuery({ queryKey: ['tags', 'with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    return useMemo(() => {
        const count = new Map<string, number>();
        for (const tg of tags) count.set((tg.alias ?? '').toLowerCase(), (count.get((tg.alias ?? '').toLowerCase()) ?? 0) + 1);
        return tags.filter((tg) => tg.id !== excludeTagId).map((tg) => ({
            ref: tagReference(tg.alias ?? '', tg.id, (count.get((tg.alias ?? '').toLowerCase()) ?? 0) <= 1),
            label: `${tg.alias || tg.code}${tg.gateway_name ? ` · ${tg.gateway_name}` : ''}`,
            unit: (tg as { eu_unit?: string }).eu_unit ?? '',
        }));
    }, [tags, excludeTagId]);
}

function TagSelect({ value, onChange, options, label }: {
    value: string; onChange: (v: string) => void; options: { ref: string; label: string }[]; label: string;
}) {
    const { t } = useTranslation();
    return (
        <select className={selectClass} value={value} onChange={(e) => onChange(e.target.value)} aria-label={label} data-testid="builder-tag-pick">
            <option value="">{t('exprBuilder.pick_tag')}</option>
            {options.map((o) => <option key={o.ref} value={o.ref}>{o.label}</option>)}
        </select>
    );
}

/** What the expression gives now, from the API's test endpoint. */
function Preview({ expression, test }: { expression: string | null; test: (e: string) => Promise<TestResult> }) {
    const { t } = useTranslation();
    const { data, error, isFetching } = useQuery({
        queryKey: ['builder-preview', expression],
        queryFn: () => test(expression as string),
        enabled: !!expression,
        retry: false,
        staleTime: 5_000,
    });
    if (!expression) return <p className="text-xs text-muted-foreground">{t('exprBuilder.incomplete')}</p>;
    const failed = error ? formatApiError(error).message : data?.error;
    // A valid expression whose inputs have not reported yet: not an error.
    const waiting = !!failed && /no value yet/i.test(failed);
    return (
        <div className="space-y-1.5 rounded-md border bg-muted/30 p-3" data-testid="builder-preview">
            <p className="text-xs text-muted-foreground">{t('exprBuilder.generated')}</p>
            <code className="block break-all text-sm">{expression}</code>
            <div role="status" className="flex items-center gap-1.5 text-xs">
                {isFetching ? (
                    <><Loader2 size={12} className="animate-spin" aria-hidden /> {t('exprBuilder.testing')}</>
                ) : waiting ? (
                    <span className="flex items-center gap-1.5 text-status-warning"><AlertCircle size={12} aria-hidden /> {t('exprBuilder.waiting')}</span>
                ) : failed ? (
                    <span className="flex items-center gap-1.5 text-status-critical"><AlertCircle size={12} aria-hidden /> {failed}</span>
                ) : data ? (
                    <span className="flex items-center gap-1.5 text-status-good">
                        <CheckCircle2 size={12} aria-hidden />
                        {t('exprBuilder.now', { value: data.value === null ? '—' : data.is_bool ? (data.value ? t('common.yes') : t('common.no')) : String(Math.round(data.value * 1000) / 1000) })}
                    </span>
                ) : null}
            </div>
        </div>
    );
}

/**
 * Sum, average, difference of tags; energy from a power; the advance of a
 * counter — chosen, filled in, previewed on the live values, then written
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
        <div className="space-y-4" data-testid="calc-builder">
            <div className="grid gap-2 sm:grid-cols-5" role="radiogroup" aria-label={t('exprBuilder.recipe')}>
                {CALC_RECIPES.map((r) => (
                    <button key={r} type="button" role="radio" aria-checked={recipe === r} onClick={() => pick(r)} data-testid={`recipe-${r}`}
                        className={cn('rounded-md border p-2 text-left text-xs transition-colors', recipe === r ? 'border-primary bg-primary/5 ring-1 ring-primary' : 'hover:bg-muted/50')}>
                        <span className="block text-sm font-medium">{t(`exprBuilder.recipe_${r}`)}</span>
                        <span className="text-muted-foreground">{t(`exprBuilder.recipe_${r}_desc`)}</span>
                    </button>
                ))}
            </div>
            <div className="grid gap-2">
                {refs.map((ref, i) => (
                    <div key={i} className="flex items-center gap-2">
                        <Label className="w-28 shrink-0 text-xs">
                            {recipe === 'difference' ? t(i === 0 ? 'exprBuilder.minuend' : 'exprBuilder.subtrahend')
                                : recipe === 'energy' ? t('exprBuilder.power_tag')
                                    : recipe === 'counter' ? t('exprBuilder.counter_tag')
                                        : t('exprBuilder.tag_n', { n: i + 1 })}
                        </Label>
                        <TagSelect value={ref} options={options} label={t('exprBuilder.tag_n', { n: i + 1 })}
                            onChange={(v) => setRefs((r) => r.map((x, j) => (j === i ? v : x)))} />
                        {refs.length > min && (
                            <Button type="button" variant="ghost" size="icon" className="size-8 shrink-0" aria-label={t('exprBuilder.remove_tag')}
                                onClick={() => setRefs((r) => r.filter((_, j) => j !== i))}><X size={14} /></Button>
                        )}
                    </div>
                ))}
                {refs.length < max && (
                    <Button type="button" variant="outline" size="sm" className="w-fit gap-1" onClick={() => setRefs((r) => [...r, ''])}>
                        <Plus size={14} aria-hidden /> {t('exprBuilder.add_tag')}
                    </Button>
                )}
            </div>
            {windowed && (
                <div className="grid gap-3 sm:grid-cols-2">
                    <div className="grid gap-1">
                        <Label htmlFor="builder-window">{t('exprBuilder.window')}</Label>
                        <Input id="builder-window" value={win} onChange={(e) => setWindow(e.target.value)} placeholder="15m" />
                        <p className="text-xs text-muted-foreground">{t(recipe === 'energy' ? 'exprBuilder.window_energy_hint' : 'exprBuilder.window_counter_hint')}</p>
                    </div>
                    {recipe === 'counter' && (
                        <div className="grid gap-1">
                            <Label htmlFor="builder-max">{t('exprBuilder.counter_max')}</Label>
                            <Input id="builder-max" value={counterMax} onChange={(e) => setCounterMax(e.target.value)} placeholder="65535" inputMode="numeric" />
                            <p className="text-xs text-muted-foreground">{t('exprBuilder.counter_max_hint')}</p>
                        </div>
                    )}
                </div>
            )}
            <Preview expression={result?.expression ?? null} test={test} />
            <div className="flex justify-end">
                <Button type="button" className="gap-2" disabled={!result} onClick={() => result && onApply(result)} data-testid="builder-apply">
                    <Wand2 size={14} aria-hidden /> {t('exprBuilder.apply')}
                </Button>
            </div>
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
        <div className="space-y-4" data-testid="rule-builder">
            <p className="text-sm text-muted-foreground">{t('exprBuilder.rule_intro')}</p>
            <div className="grid gap-3 sm:grid-cols-[2fr_auto_1fr]">
                <div className="grid gap-1">
                    <Label>{t('exprBuilder.rule_tag')}</Label>
                    <TagSelect value={ref} onChange={setRef} options={options} label={t('exprBuilder.rule_tag')} />
                </div>
                <div className="grid gap-1">
                    <Label htmlFor="builder-op">{t('exprBuilder.rule_op')}</Label>
                    <select id="builder-op" className={selectClass} value={op} onChange={(e) => setOp(e.target.value as Comparator)}>
                        {COMPARATORS.map((c) => <option key={c} value={c}>{t(`exprBuilder.op_${{ '>': 'gt', '>=': 'ge', '<': 'lt', '<=': 'le' }[c]}`)}</option>)}
                    </select>
                </div>
                <div className="grid gap-1">
                    <Label htmlFor="builder-threshold">{t('exprBuilder.threshold')}{unit ? ` (${unit})` : ''}</Label>
                    <Input id="builder-threshold" data-testid="builder-threshold" value={threshold} onChange={(e) => setThreshold(e.target.value)} inputMode="decimal" placeholder="80" />
                </div>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
                <div className="grid gap-1">
                    <Label htmlFor="builder-duration">{t('exprBuilder.duration')}</Label>
                    <Input id="builder-duration" data-testid="builder-duration" value={duration} onChange={(e) => setDuration(e.target.value)} placeholder="5m" />
                    <p className="text-xs text-muted-foreground">{t('exprBuilder.duration_hint')}</p>
                </div>
                <div className="grid gap-1">
                    <Label htmlFor="builder-hyst">{t('exprBuilder.hysteresis')}</Label>
                    <Input id="builder-hyst" value={hysteresis} onChange={(e) => setHysteresis(e.target.value)} inputMode="decimal" placeholder="2" />
                    <p className="text-xs text-muted-foreground">{t('exprBuilder.hysteresis_hint')}</p>
                </div>
            </div>
            {result && (
                <p className="text-sm">
                    {t('exprBuilder.rule_sentence', { condition: result.condition, duration: result.forText === '0' ? t('exprBuilder.at_once') : result.forText })}
                    {result.clearCondition && <> {t('exprBuilder.rule_clears', { clear: result.clearCondition })}</>}
                </p>
            )}
            <Preview expression={result?.condition ?? null} test={test} />
            <div className="flex justify-end">
                <Button type="button" className="gap-2" disabled={!result} onClick={() => result && onApply(result)} data-testid="builder-apply">
                    <Wand2 size={14} aria-hidden /> {t('exprBuilder.apply')}
                </Button>
            </div>
        </div>
    );
}
