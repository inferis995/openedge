import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { formatValue, parseNumber } from '@/lib/trendFormat';
import type { ScaleMode } from '@/lib/trendView';

type Kind = 'auto' | 'zero' | 'range' | 'fixed';

/** How the scale of an axis is chosen. Two typed numbers count as soon as they make a scale. */
export function ScaleEditor({ mode, range, shown, decimals, unit, onChange }: {
    mode: ScaleMode | undefined;
    /** The tag's own range, when it has one. */
    range: [number, number] | null;
    /** What the axis shows, to begin from. */
    shown: () => { min: number; max: number } | undefined;
    decimals: number;
    unit: string;
    onChange: (m: ScaleMode | null) => void;
}) {
    const { t, i18n } = useTranslation();
    const id = useId();
    const kind: Kind = mode === undefined ? 'auto' : typeof mode === 'string' ? mode : 'fixed';
    const text = (v: number) => String(v).replace('.', formatValue(0.5, 1, i18n.language)[1]);
    const [lo, setLo] = useState(() => text(typeof mode === 'object' ? mode.min : shown()?.min ?? 0));
    const [hi, setHi] = useState(() => text(typeof mode === 'object' ? mode.max : shown()?.max ?? 100));
    const wrong = (a: string, b: string) => {
        const x = parseNumber(a), y = parseNumber(b);
        return x === null || y === null ? t('trendPage.scale_not_number') : x >= y ? t('trendPage.scale_order') : null;
    };
    const type = (a: string, b: string) => {
        setLo(a); setHi(b);
        const min = parseNumber(a), max = parseNumber(b);
        if (min !== null && max !== null && min < max) onChange({ min, max });
    };
    const choose = (k: Kind) => {
        if (k === 'fixed') type(lo, hi);
        else onChange(k === 'auto' ? null : k);
    };
    const problem = kind === 'fixed' ? wrong(lo, hi) : null;
    return (
        <div className="grid gap-3">
            <Field label={t('trendPage.scale')} htmlFor={`${id}-mode`}>
                <NativeSelect id={`${id}-mode`} className="w-full" value={kind} onChange={e => choose(e.target.value as Kind)}>
                    <option value="auto">{t('trendPage.scale_auto')}</option>
                    <option value="zero">{t('trendPage.scale_zero')}</option>
                    <option value="range" disabled={!range}>
                        {range ? t('trendPage.scale_range', { min: formatValue(range[0], decimals, i18n.language), max: formatValue(range[1], decimals, i18n.language), unit }) : t('trendPage.scale_no_range')}
                    </option>
                    <option value="fixed">{t('trendPage.scale_fixed')}</option>
                </NativeSelect>
            </Field>
            {kind === 'fixed' && (
                <>
                    <div className="grid grid-cols-2 gap-2">
                        <Field label={t('trendPage.scale_from')} htmlFor={`${id}-lo`}>
                            <Input id={`${id}-lo`} inputMode="decimal" value={lo} aria-invalid={!!problem} onChange={e => type(e.target.value, hi)} />
                        </Field>
                        <Field label={t('trendPage.scale_to')} htmlFor={`${id}-hi`}>
                            <Input id={`${id}-hi`} inputMode="decimal" value={hi} aria-invalid={!!problem} onChange={e => type(lo, e.target.value)} />
                        </Field>
                    </div>
                    {problem && <p className="text-xs text-status-critical" role="alert">{problem}</p>}
                </>
            )}
        </div>
    );
}
