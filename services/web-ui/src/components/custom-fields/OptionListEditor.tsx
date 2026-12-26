import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Plus, Trash2 } from '@/components/icons';
import type { CustomOption } from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Textarea } from '@/components/ui/textarea';
import { cn } from '@/lib/utils';
import { OPTION_COLORS, optionColor, slugify } from '@/lib/customFields';

/**
 * The options of a choice: label (Italian and English), colour, order. The
 * value an option is stored as comes from its first label and is kept when
 * the label changes later (renaming an option never breaks data); a list can
 * be pasted, one option per line.
 */
export function OptionListEditor({ options, onChange, lockedValues }: {
    options: CustomOption[];
    onChange: (o: CustomOption[]) => void;
    /** The values already stored on records: they cannot change. */
    lockedValues?: Set<string>;
}) {
    const { t } = useTranslation();
    const [paste, setPaste] = useState<string | null>(null);
    const set = (i: number, p: Partial<CustomOption>) => onChange(options.map((o, j) => (j === i ? { ...o, ...p } : o)));
    const move = (i: number, by: number) => {
        const next = [...options];
        const [o] = next.splice(i, 1);
        next.splice(i + by, 0, o);
        onChange(next);
    };
    const add = () => onChange([...options, { value: '', label: '', color: OPTION_COLORS[options.length % OPTION_COLORS.length] }]);
    const applyPaste = () => {
        const lines = (paste ?? '').split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
        const have = new Set(options.map((o) => o.value));
        const fresh = lines.filter((l) => !have.has(slugify(l))).map((l, k) => ({
            value: slugify(l), label: l, color: OPTION_COLORS[(options.length + k) % OPTION_COLORS.length],
        }));
        onChange([...options, ...fresh]);
        setPaste(null);
    };
    return (
        <div className="space-y-3" data-testid="option-list-editor">
            {options.length > 0 && (
                <div className="hidden grid-cols-[2.25rem_minmax(0,1fr)_minmax(0,1fr)_6.75rem] gap-2 text-xs font-medium text-muted-foreground sm:grid" aria-hidden>
                    <span />
                    <span>{t('customFields.options.label')}</span>
                    <span>{t('customFields.options.label_en')}</span>
                </div>
            )}
            <ul className="space-y-2 max-sm:divide-y max-sm:border-y">
                {options.map((o, i) => {
                    const used = lockedValues?.has(o.value);
                    return (
                        <li key={i} className="grid grid-cols-[2.75rem_minmax(0,1fr)] items-start gap-2 max-sm:py-3 sm:grid-cols-[2.25rem_minmax(0,1fr)_minmax(0,1fr)_6.75rem]">
                            <ColorPick value={o.color} onChange={(c) => set(i, { color: c })} label={t('customFields.options.color_of', { what: o.label || t('customFields.options.nth', { n: i + 1 }) })} />
                            <div className="min-w-0">
                                <Input value={o.label} placeholder={t('customFields.options.label_ph')} aria-label={t('customFields.options.label')}
                                    onChange={(e) => set(i, { label: e.target.value, value: o.value && (used || o.value !== slugify(o.label)) ? o.value : slugify(e.target.value) })} />
                                {o.value && (
                                    <p className="mt-0.5 truncate text-xs text-muted-foreground" title={t('customFields.options.value_help')}>
                                        <span className="font-mono">{o.value}</span>{used && `, ${t('customFields.options.in_use')}`}
                                    </p>
                                )}
                            </div>
                            <Input className="max-sm:col-start-2" value={o.label_en ?? ''} placeholder={t('customFields.options.label_en_ph')}
                                aria-label={t('customFields.options.label_en')} onChange={(e) => set(i, { label_en: e.target.value })} />
                            <div className="flex max-sm:col-start-2">
                                <IconButton icon={ArrowUp} label={t('customFields.options.up')} disabled={i === 0} onClick={() => move(i, -1)} />
                                <IconButton icon={ArrowDown} label={t('customFields.options.down')} disabled={i === options.length - 1} onClick={() => move(i, 1)} />
                                <IconButton icon={Trash2} label={used ? t('customFields.options.in_use_help') : t('customFields.options.remove')} disabled={used}
                                    onClick={() => onChange(options.filter((_, j) => j !== i))} />
                            </div>
                        </li>
                    );
                })}
            </ul>
            {paste !== null ? (
                <div className="space-y-2 border-l-2 pl-3">
                    <Textarea rows={4} autoFocus value={paste} onChange={(e) => setPaste(e.target.value)} placeholder={t('customFields.options.paste_ph')}
                        aria-label={t('customFields.options.paste')} />
                    <div className="flex justify-end gap-2">
                        <Button type="button" variant="outline" size="sm" onClick={() => setPaste(null)}>{t('common.cancel')}</Button>
                        <Button type="button" size="sm" onClick={applyPaste} disabled={!paste?.trim()}>{t('customFields.options.paste_add')}</Button>
                    </div>
                </div>
            ) : (
                <div className="flex flex-wrap gap-2">
                    <Button type="button" variant="outline" size="sm" onClick={add}><Plus className="size-4" aria-hidden /> {t('customFields.options.add')}</Button>
                    <Button type="button" variant="outline" size="sm" onClick={() => setPaste('')}>{t('customFields.options.paste')}</Button>
                </div>
            )}
        </div>
    );
}

/** What each saved colour is called, in the order of OPTION_COLORS. */
const COLOR_KEYS = ['red', 'orange', 'amber', 'green', 'teal', 'blue', 'violet', 'magenta', 'grey', 'black', 'light'];

function ColorPick({ value, onChange, label }: { value?: string; onChange: (c: string | undefined) => void; label: string }) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    const pick = (c: string | undefined) => { onChange(c); setOpen(false); };
    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>
                <button type="button" aria-label={label} title={label} className="grid size-9 place-items-center rounded-md border border-input bg-card hover:bg-muted max-sm:size-11">
                    <span aria-hidden className={cn('size-5 rounded-sm border', value ? 'border-foreground/15' : 'border-dashed border-input')} style={value ? { background: optionColor(value) } : undefined} />
                </button>
            </PopoverTrigger>
            <PopoverContent align="start" className="w-auto space-y-2 p-3">
                <div className="grid grid-cols-6 gap-1.5" role="listbox" aria-label={label}>
                    {OPTION_COLORS.map((c, i) => (
                        <button key={c} type="button" role="option" aria-selected={c === value} aria-label={t(`customFields.color.${COLOR_KEYS[i]}`)} title={t(`customFields.color.${COLOR_KEYS[i]}`)}
                            className={cn('size-8 rounded-sm border border-foreground/15 max-sm:size-11', c === value && 'ring-2 ring-ring ring-offset-2 ring-offset-popover')} style={{ background: optionColor(c) }}
                            onClick={() => pick(c)} />
                    ))}
                </div>
                <Button type="button" variant="outline" size="sm" className="w-full" onClick={() => pick(undefined)}>{t('customFields.options.no_color')}</Button>
            </PopoverContent>
        </Popover>
    );
}
