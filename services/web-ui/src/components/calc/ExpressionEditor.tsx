import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertCircle, ChevronDown, Loader2 } from '@/components/icons';

import { tagReference, TestResult } from '@/api/calc';
import { formatApiError } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { StatusBadge } from '@/components/ui/status-badge';
import { HighlightedExpression } from './ExpressionView';
import { formatFigure } from './format';
import { TagList } from './TagList';
import { useCalcTags } from './useCalcTags';

// The functions offered as snippets, inserted at the cursor; what each does
// is in calcPage.fn.
const SNIPPETS: { id: string; text: string }[] = [
    { id: 'integral', text: 'integral(TAG, "15m")' },
    { id: 'avg', text: 'avg(TAG, "5m")' },
    { id: 'delta', text: 'delta(TAG, "1h")' },
    { id: 'counter_delta', text: 'counter_delta(TAG, "1h")' },
    { id: 'max', text: 'max(TAG, "1h")' },
    { id: 'good', text: 'good(TAG) ? TAG : 0' },
    { id: 'clamp', text: 'clamp(x, 0, 100)' },
    { id: 'round', text: 'round(x, 2)' },
];

interface Props {
    id?: string;
    value: string;
    onChange: (v: string) => void;
    /** Evaluates the expression now (the API's test endpoint). */
    test: (expression: string) => Promise<TestResult>;
    /** The calculated tag being edited: excluded from the picker. */
    excludeTagId?: number;
    placeholder?: string;
    rows?: number;
    /** Told the result of the latest test, for the caller's validation. */
    onResult?: (ok: boolean) => void;
    /** Distinguishes the tests of different editors (cache key). */
    scope?: string;
}

// The coloured text and the textarea over it must break their lines at the
// same places: one set of classes for both.
const TYPE = 'm-0 w-full whitespace-pre-wrap px-3 py-2 font-mono text-sm leading-6 [overflow-wrap:break-word] max-sm:text-base max-sm:leading-6';

/** One of the menus under the text: tags, functions. */
function InsertMenu({ label, open, onOpenChange, children }: { label: string; open: boolean; onOpenChange: (o: boolean) => void; children: ReactNode }) {
    return (
        <Popover open={open} onOpenChange={onOpenChange}>
            <PopoverTrigger asChild>
                <Button type="button" variant="ghost" size="sm" className="gap-1 px-2">
                    {label} <ChevronDown className="size-4 text-muted-foreground" aria-hidden />
                </Button>
            </PopoverTrigger>
            <PopoverContent className="w-[26rem] max-w-[calc(100vw-2rem)] p-0" align="start" collisionPadding={8}>{children}</PopoverContent>
        </Popover>
    );
}

/**
 * An expression with a tag picker and a live preview: what the expression
 * gives right now, on the live values, or why it cannot be saved.
 */
export function ExpressionEditor({ id, value, onChange, test, excludeTagId, placeholder, rows = 3, onResult, scope = '' }: Props) {
    const { t } = useTranslation();
    const ref = useRef<HTMLTextAreaElement>(null);
    const [menu, setMenu] = useState<'tag' | 'function' | null>(null);
    const tags = useCalcTags();
    const aliasCount = useMemo(() => {
        const m = new Map<string, number>();
        for (const tg of tags) m.set((tg.alias ?? '').toLowerCase(), (m.get((tg.alias ?? '').toLowerCase()) ?? 0) + 1);
        return m;
    }, [tags]);

    // The live preview: half a second after the last keystroke.
    const [debounced, setDebounced] = useState(value);
    useEffect(() => {
        const timer = setTimeout(() => setDebounced(value), 500);
        return () => clearTimeout(timer);
    }, [value]);
    const expr = debounced.trim();
    const preview = useQuery({
        queryKey: ['calc-test', scope, expr],
        queryFn: () => test(expr),
        enabled: expr !== '',
        retry: false,
        staleTime: 2000,
    });
    const settled = expr === value.trim() && !preview.isFetching;
    const result: TestResult | null = expr !== '' && preview.isSuccess ? preview.data : null;
    const error = expr !== '' && preview.isError ? formatApiError(preview.error).message : null;
    const busy = expr !== '' && !settled;
    const ok = value.trim() !== '' && settled && preview.isSuccess;
    useEffect(() => {
        onResult?.(ok);
    }, [ok, onResult]);

    const insert = (text: string) => {
        const el = ref.current;
        const start = el?.selectionStart ?? value.length;
        const end = el?.selectionEnd ?? value.length;
        const next = value.slice(0, start) + text + value.slice(end);
        onChange(next);
        setMenu(null);
        requestAnimationFrame(() => {
            el?.focus();
            const pos = start + text.length;
            el?.setSelectionRange(pos, pos);
        });
    };

    return (
        <div className="overflow-hidden rounded-md border border-input bg-card focus-within:border-ring focus-within:ring-1 focus-within:ring-ring">
            <div className="relative" style={{ minHeight: rows * 24 + 16 }}>
                <pre aria-hidden className={TYPE}><HighlightedExpression text={value} />{'\n'}</pre>
                <textarea id={id} ref={ref} value={value} spellCheck={false} placeholder={placeholder}
                    autoCapitalize="off" autoCorrect="off" autoComplete="off"
                    className={cn(TYPE, 'absolute inset-0 h-full resize-none overflow-hidden border-0 bg-transparent text-transparent caret-foreground outline-hidden selection:bg-primary/25 placeholder:text-muted-foreground focus-visible:outline-hidden')}
                    onChange={(e) => onChange(e.target.value)} />
            </div>
            <div className="flex flex-wrap items-center gap-1 border-t bg-muted/50 px-1.5 py-1">
                <InsertMenu label={t('calcPage.insert_tag')} open={menu === 'tag'} onOpenChange={(o) => setMenu(o ? 'tag' : null)}>
                    <TagList excludeTagId={excludeTagId} onPick={(tg) =>
                        insert(tagReference(tg.alias ?? '', tg.id, (aliasCount.get((tg.alias ?? '').toLowerCase()) ?? 0) <= 1))} />
                </InsertMenu>
                <InsertMenu label={t('calcPage.insert_function')} open={menu === 'function'} onOpenChange={(o) => setMenu(o ? 'function' : null)}>
                    <ul className="divide-y">
                        {SNIPPETS.map((s) => (
                            <li key={s.id}>
                                <button type="button" onClick={() => insert(s.text)}
                                    className="block w-full px-3 py-1.5 text-left hover:bg-accent focus-visible:-outline-offset-2 max-sm:py-2.5">
                                    <code className="block text-xs"><HighlightedExpression text={s.text} /></code>
                                    <span className="block text-xs text-muted-foreground">{t(`calcPage.fn.${s.id}`)}</span>
                                </button>
                            </li>
                        ))}
                    </ul>
                </InsertMenu>
            </div>
            <div className="border-t px-3 py-2 text-sm" aria-live="polite">
                {busy && <span className="flex items-center gap-2 text-muted-foreground"><Loader2 size={16} className="animate-spin" aria-hidden /> {t('calcPage.evaluating')}</span>}
                {!busy && error && (
                    <div className="flex items-start gap-2 text-status-critical">
                        <AlertCircle size={16} className="mt-0.5 shrink-0" aria-hidden />
                        <pre className="min-w-0 whitespace-pre-wrap font-mono text-xs leading-5">{error}</pre>
                    </div>
                )}
                {!busy && !error && result && <Result result={result} />}
                {!busy && !error && !result && <span className="text-muted-foreground">{t('calcPage.preview_hint')}</span>}
            </div>
        </div>
    );
}

/** What it gives now, and the value of each tag it read. */
function Result({ result }: { result: TestResult }) {
    const { t } = useTranslation();
    const shown = result.value === null ? '–'
        : result.is_bool ? t(result.value !== 0 ? 'calcPage.result_true' : 'calcPage.result_false')
            : formatFigure(result.value);
    return (
        <div className="space-y-1.5">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span className="text-muted-foreground">{t('calcPage.preview_now')}</span>
                <span className="text-base font-semibold">{shown}</span>
                {result.quality !== 0 && (
                    <StatusBadge tone="warning">{t(result.quality === 1 ? 'calcPage.quality_uncertain' : 'calcPage.quality_bad')}</StatusBadge>
                )}
            </div>
            {result.error && <p className="text-xs text-status-warning">{result.error}</p>}
            {result.inputs.length > 0 && (
                <dl className="grid gap-x-6 border-t pt-1.5 text-xs sm:grid-cols-2">
                    {result.inputs.map((i) => (
                        <div key={i.id} className="flex min-w-0 items-baseline justify-between gap-3 py-0.5">
                            <dt className="flex min-w-0 items-baseline gap-2 text-muted-foreground" title={i.alias}>
                                {i.alias && <span className="truncate">{i.alias}</span>}<span className="shrink-0 font-mono">t{i.id}</span>
                            </dt>
                            <dd className="shrink-0 font-medium">{formatFigure(i.value)}</dd>
                        </div>
                    ))}
                </dl>
            )}
        </div>
    );
}
