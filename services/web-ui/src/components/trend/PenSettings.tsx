import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import type { Line } from '@/api/history';
import { Check, Settings2 } from '@/components/icons';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { NativeSelect } from '@/components/ui/native-select';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Switch } from '@/components/ui/switch';
import { cn } from '@/lib/utils';
import { isState } from '@/lib/trendData';
import { PEN_COLORS, type PenView, type ScaleMode } from '@/lib/trendView';
import { colorOf, type ChartPen } from './chart/scene';
import { ScaleEditor } from './ScaleEditor';

/** The first place with this colour that no other pen has: the same colour twice gets another dash. */
export function slotOf(color: number, pen: PenView, all: PenView[]): number {
    if (pen.slot % PEN_COLORS === color) return pen.slot;
    let slot = color;
    while (all.some(p => p.id !== pen.id && p.slot === slot)) slot += PEN_COLORS;
    return slot;
}

export function PenSettings({ pen, pens, series, tagLine, scale, range, shown, sharesScale, onChange, onScale }: {
    pen: ChartPen;
    pens: ChartPen[];
    series: string[];
    /** How the tag is drawn when nothing is chosen. */
    tagLine: Line | undefined;
    scale: ScaleMode | undefined;
    range: [number, number] | null;
    shown: [number, number] | null;
    /** Other pens are on the same scale. */
    sharesScale: boolean;
    onChange: (c: Partial<Omit<PenView, 'id'>>) => void;
    onScale: (m: ScaleMode | null) => void;
}) {
    const { t } = useTranslation();
    const id = useId();
    const state = isState(pen.tag);
    return (
        <Popover>
            <PopoverTrigger asChild>
                <IconButton icon={Settings2} size="sm" label={t('trendPage.pen_settings', { name: pen.label })} className="max-sm:size-11" />
            </PopoverTrigger>
            <PopoverContent align="end" className="max-h-[min(34rem,var(--radix-popover-content-available-height))] overflow-y-auto">
                <div className="grid gap-4">
                    <p className="break-words font-semibold">{pen.label}</p>
                    <div className="grid gap-1.5" role="radiogroup" aria-label={t('trendPage.color')}>
                        <span className="text-sm font-medium">{t('trendPage.color')}</span>
                        <div className="flex gap-1.5">
                            {series.slice(0, PEN_COLORS).map((_, i) => {
                                const on = pen.slot % PEN_COLORS === i;
                                return (
                                    <button key={i} type="button" role="radio" aria-checked={on} aria-label={t('trendPage.color_n', { n: i + 1 })}
                                        onClick={() => onChange({ slot: slotOf(i, pen, pens) })} style={{ background: colorOf({ series }, i) }}
                                        className={cn('flex size-8 items-center justify-center rounded-md text-white max-sm:size-11', on && 'ring-2 ring-ring ring-offset-2 ring-offset-popover')}>
                                        {on && <Check size={20} />}
                                    </button>
                                );
                            })}
                        </div>
                    </div>
                    {!state && (
                        <>
                            <div className="grid gap-1.5">
                                <span className="text-sm font-medium">{t('trendPage.width')}</span>
                                <Segmented label={t('trendPage.width')} value={pen.width} onValueChange={width => onChange({ width })}
                                    options={([1, 2, 3] as const).map(value => ({ value, label: t(`trendPage.width_${value}`) }))} />
                            </div>
                            <Field label={t('trendPage.line')} htmlFor={`${id}-line`}>
                                <NativeSelect id={`${id}-line`} className="w-full" value={pen.line ?? ''}
                                    onChange={e => onChange({ line: (e.target.value || undefined) as Line | undefined })}>
                                    <option value="">{t(!tagLine ? 'trendPage.line_auto' : tagLine === 'linear' ? 'trendPage.line_auto_linear' : 'trendPage.line_auto_step')}</option>
                                    <option value="step">{t('trendPage.line_step')}</option>
                                    <option value="linear">{t('trendPage.line_linear')}</option>
                                </NativeSelect>
                            </Field>
                            <ScaleEditor key={String(pen.own)} mode={scale} range={range} shown={shown} decimals={pen.tag.decimals} unit={pen.tag.unit} onChange={onScale} />
                            {(sharesScale || pen.own) && (
                                <Toggle id={`${id}-own`} checked={pen.own} onChange={own => onChange({ own })} label={t('trendPage.scale_own')} />
                            )}
                            <Toggle id={`${id}-limits`} checked={pen.limits} onChange={limits => onChange({ limits })} label={t('trendPage.limits')} />
                        </>
                    )}
                </div>
            </PopoverContent>
        </Popover>
    );
}

function Toggle({ id, checked, onChange, label }: { id: string; checked: boolean; onChange: (v: boolean) => void; label: string }) {
    return (
        <label htmlFor={id} className="flex min-h-8 cursor-pointer items-center justify-between gap-3 text-sm max-sm:min-h-11">
            {label}
            <Switch id={id} checked={checked} onCheckedChange={onChange} />
        </label>
    );
}
