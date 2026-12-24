import { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertCircle, CheckCircle2, Loader2, Plus, Search } from '@/components/icons';

import { tagsApi } from '@/api/tags';
import { tagReference, TestResult } from '@/api/calc';
import { formatApiError } from '@/lib/api-error-handler';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';

// The functions offered as snippets, inserted at the cursor.
const SNIPPETS: { label: string; text: string }[] = [
    { label: 'integral', text: 'integral(TAG, "15m")' },
    { label: 'avg', text: 'avg(TAG, "5m")' },
    { label: 'delta', text: 'delta(TAG, "1h")' },
    { label: 'counter_delta', text: 'counter_delta(TAG, "1h")' },
    { label: 'min / max', text: 'max(TAG, "1h")' },
    { label: 'good', text: 'good(TAG) ? TAG : 0' },
    { label: 'clamp', text: 'clamp(x, 0, 100)' },
    { label: 'round', text: 'round(x, 2)' },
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

const qualityLabel = (q: number | null | undefined, t: (k: string) => string) =>
    q === 0 ? t('calcPage.quality_good') : q === 1 ? t('calcPage.quality_uncertain') : t('calcPage.quality_bad');

/**
 * An expression with a tag picker and a live preview: what the expression
 * gives right now, on the live values, or why it cannot be saved.
 */
export function ExpressionEditor({ id, value, onChange, test, excludeTagId, placeholder, rows = 3, onResult, scope = '' }: Props) {
    const { t } = useTranslation();
    const ref = useRef<HTMLTextAreaElement>(null);
    const [pickerOpen, setPickerOpen] = useState(false);
    const [search, setSearch] = useState('');

    const { data: tags = [] } = useQuery({
        queryKey: ['tags', 'with-hierarchy'],
        queryFn: tagsApi.getAllWithHierarchy,
        staleTime: 60_000,
    });
    const aliasCount = useMemo(() => {
        const m = new Map<string, number>();
        for (const tg of tags) m.set((tg.alias ?? '').toLowerCase(), (m.get((tg.alias ?? '').toLowerCase()) ?? 0) + 1);
        return m;
    }, [tags]);
    const filtered = useMemo(() => {
        const q = search.trim().toLowerCase();
        return tags
            .filter((tg) => tg.id !== excludeTagId)
            .filter((tg) => !q || (tg.alias ?? '').toLowerCase().includes(q) || tg.code.toLowerCase().includes(q)
                || String(tg.id) === q || (tg.area_name ?? '').toLowerCase().includes(q))
            .slice(0, 200);
    }, [tags, search, excludeTagId]);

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
        requestAnimationFrame(() => {
            el?.focus();
            const pos = start + text.length;
            el?.setSelectionRange(pos, pos);
        });
    };

    return (
        <div className="grid gap-2">
            <Textarea id={id} ref={ref} value={value} rows={rows} spellCheck={false}
                className="font-mono text-sm" placeholder={placeholder}
                onChange={(e) => onChange(e.target.value)} />
            <div className="flex flex-wrap items-center gap-2">
                <Popover open={pickerOpen} onOpenChange={setPickerOpen}>
                    <PopoverTrigger asChild>
                        <Button type="button" variant="outline" size="sm" className="gap-1">
                            <Plus size={16} /> {t('calcPage.insert_tag')}
                        </Button>
                    </PopoverTrigger>
                    <PopoverContent className="w-[420px] p-2" align="start">
                        <div className="relative mb-2">
                            <Search size={16} className="absolute left-2 top-3 text-muted-foreground" />
                            <Input autoFocus className="pl-7" value={search} placeholder={t('calcPage.search_tag')}
                                onChange={(e) => setSearch(e.target.value)} />
                        </div>
                        <div className="max-h-72 overflow-y-auto">
                            {filtered.length === 0 && (
                                <p className="p-2 text-sm text-muted-foreground">{t('calcPage.no_tag')}</p>
                            )}
                            {filtered.map((tg) => (
                                <button key={tg.id} type="button"
                                    className="flex w-full items-center justify-between gap-2 rounded px-2 py-1.5 text-left text-sm hover:bg-accent"
                                    onClick={() => {
                                        insert(tagReference(tg.alias ?? '', tg.id,
                                            (aliasCount.get((tg.alias ?? '').toLowerCase()) ?? 0) <= 1));
                                        setPickerOpen(false);
                                        setSearch('');
                                    }}>
                                    <span className="truncate">
                                        <span className="font-medium">{tg.alias || tg.code}</span>
                                        <span className="ml-2 text-xs text-muted-foreground">
                                            {[tg.site_name, tg.area_name, tg.gateway_name].filter(Boolean).join(' / ')}
                                        </span>
                                    </span>
                                    <span className="shrink-0 font-mono text-xs text-muted-foreground">t{tg.id}{tg.eu_unit ? ` · ${tg.eu_unit}` : ''}</span>
                                </button>
                            ))}
                        </div>
                    </PopoverContent>
                </Popover>
                {SNIPPETS.map((s) => (
                    <Button key={s.label} type="button" variant="ghost" size="sm" className="h-7 px-2 font-mono text-xs"
                        onClick={() => insert(s.text)}>
                        {s.label}
                    </Button>
                ))}
            </div>
            <div className="rounded-md border bg-muted/30 p-2 text-sm min-h-[2.5rem]" aria-live="polite">
                {busy && <span className="flex items-center gap-2 text-muted-foreground"><Loader2 size={16} className="animate-spin" /> {t('calcPage.evaluating')}</span>}
                {!busy && error && (
                    <pre className="flex items-start gap-2 whitespace-pre-wrap font-mono text-xs text-red-500">
                        <AlertCircle size={16} className="mt-0.5 shrink-0" />{error}
                    </pre>
                )}
                {!busy && !error && result && (
                    <div className="grid gap-1">
                        <div className="flex items-center gap-2">
                            {result.quality === 0
                                ? <CheckCircle2 size={16} className="text-emerald-500" />
                                : <AlertCircle size={16} className="text-amber-500" />}
                            <span>{t('calcPage.preview_now')}</span>
                            <span className="font-mono font-semibold">
                                {result.value === null ? '—' : result.is_bool ? String(result.value !== 0) : result.value}
                            </span>
                            <span className="text-xs text-muted-foreground">({qualityLabel(result.quality, t)})</span>
                        </div>
                        {result.error && <p className="text-xs text-amber-600">{result.error}</p>}
                        {result.inputs.length > 0 && (
                            <p className="text-xs text-muted-foreground">
                                {result.inputs.map((i) => `${i.alias || 't' + i.id} = ${i.value ?? '—'}`).join(' · ')}
                            </p>
                        )}
                    </div>
                )}
                {!busy && !error && !result && <span className="text-muted-foreground">{t('calcPage.preview_hint')}</span>}
            </div>
        </div>
    );
}
