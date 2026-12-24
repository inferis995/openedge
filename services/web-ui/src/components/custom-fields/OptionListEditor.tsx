import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, ClipboardPaste, Plus, Trash2 } from '@/components/icons';
import type { CustomOption } from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { cn } from '@/lib/utils';
import { OPTION_COLORS, slugify } from '@/lib/customFields';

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
        <div className="space-y-2" data-testid="option-list-editor">
            {options.length > 0 && (
                <div className="hidden grid-cols-[auto_minmax(0,1fr)_minmax(0,1fr)_auto] gap-2 px-1 text-xs text-muted-foreground sm:grid">
                    <span className="w-9">{t('customFields.options.color')}</span>
                    <span>{t('customFields.options.label')}</span>
                    <span>{t('customFields.options.label_en')}</span>
                    <span className="w-[104px]" />
                </div>
            )}
            <ul className="space-y-2">
                {options.map((o, i) => (
                    <li key={i} className="grid grid-cols-[auto_minmax(0,1fr)_auto] gap-2 rounded-md border p-2 sm:grid-cols-[auto_minmax(0,1fr)_minmax(0,1fr)_auto] sm:border-0 sm:p-0">
                        <ColorPick value={o.color} onChange={(c) => set(i, { color: c })} label={t('customFields.options.color_of', { what: o.label || `#${i + 1}` })} />
                        <div className="min-w-0">
                            <Input value={o.label} placeholder={t('customFields.options.label_ph')} aria-label={t('customFields.options.label')}
                                onChange={(e) => set(i, { label: e.target.value, value: o.value && (lockedValues?.has(o.value) || o.value !== slugify(o.label)) ? o.value : slugify(e.target.value) })} />
                            <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground" title={t('customFields.options.value_help')}>
                                {o.value || '—'}{lockedValues?.has(o.value) ? ` · ${t('customFields.options.in_use')}` : ''}
                            </p>
                        </div>
                        <Input className="col-span-2 sm:col-span-1" value={o.label_en ?? ''} placeholder={t('customFields.options.label_en_ph')}
                            aria-label={t('customFields.options.label_en')} onChange={(e) => set(i, { label_en: e.target.value })} />
                        <div className="col-start-3 row-start-1 flex items-start gap-0.5 sm:col-start-auto sm:row-start-auto">
                            <Button type="button" variant="ghost" size="icon" className="size-9" disabled={i === 0} onClick={() => move(i, -1)}
                                aria-label={t('customFields.options.up')}><ArrowUp className="size-4" /></Button>
                            <Button type="button" variant="ghost" size="icon" className="size-9" disabled={i === options.length - 1} onClick={() => move(i, 1)}
                                aria-label={t('customFields.options.down')}><ArrowDown className="size-4" /></Button>
                            <Button type="button" variant="ghost" size="icon" className="size-9 text-status-critical" disabled={lockedValues?.has(o.value)}
                                title={lockedValues?.has(o.value) ? t('customFields.options.in_use_help') : undefined}
                                onClick={() => onChange(options.filter((_, j) => j !== i))} aria-label={t('customFields.options.remove')}><Trash2 className="size-4" /></Button>
                        </div>
                    </li>
                ))}
            </ul>
            {paste !== null ? (
                <div className="space-y-2 rounded-md border p-3">
                    <Textarea rows={4} autoFocus value={paste} onChange={(e) => setPaste(e.target.value)} placeholder={t('customFields.options.paste_ph')}
                        aria-label={t('customFields.options.paste')} />
                    <div className="flex justify-end gap-2">
                        <Button type="button" variant="ghost" size="sm" onClick={() => setPaste(null)}>{t('common.cancel')}</Button>
                        <Button type="button" size="sm" onClick={applyPaste} disabled={!paste?.trim()}>{t('customFields.options.paste_add')}</Button>
                    </div>
                </div>
            ) : (
                <div className="flex flex-wrap gap-2">
                    <Button type="button" variant="outline" size="sm" className="gap-1" onClick={add}><Plus className="size-4" aria-hidden /> {t('customFields.options.add')}</Button>
                    <Button type="button" variant="ghost" size="sm" className="gap-1" onClick={() => setPaste('')}><ClipboardPaste className="size-4" aria-hidden /> {t('customFields.options.paste')}</Button>
                </div>
            )}
        </div>
    );
}

function ColorPick({ value, onChange, label }: { value?: string; onChange: (c: string | undefined) => void; label: string }) {
    const { t } = useTranslation();
    const [open, setOpen] = useState(false);
    return (
        <div className="relative">
            <button type="button" aria-label={label} aria-expanded={open} onClick={() => setOpen((v) => !v)}
                className={cn('size-9 rounded-md border', !value && 'bg-[repeating-linear-gradient(45deg,transparent,transparent_4px,hsl(var(--muted))_4px,hsl(var(--muted))_8px)]')}
                style={value ? { background: value } : undefined} />
            {open && (
                <div className="absolute left-0 top-10 z-50 grid w-48 grid-cols-6 gap-1.5 rounded-md border bg-popover p-2 shadow-md" role="listbox" aria-label={label}>
                    {OPTION_COLORS.map((c) => (
                        <button key={c} type="button" role="option" aria-selected={c === value} aria-label={c}
                            className={cn('size-6 rounded border', c === value && 'ring-2 ring-ring ring-offset-1')} style={{ background: c }}
                            onClick={() => { onChange(c); setOpen(false); }} />
                    ))}
                    <button type="button" className="col-span-6 mt-1 rounded border px-2 py-1 text-xs text-muted-foreground hover:bg-muted"
                        onClick={() => { onChange(undefined); setOpen(false); }}>{t('customFields.options.no_color')}</button>
                </div>
            )}
        </div>
    );
}
