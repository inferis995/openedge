import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Plus, X } from '@/components/icons';
import type { SynopticWidget } from '@/api/synoptics';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import type { TagWithHierarchy } from '@/types/trend';
import { extractProps, sanitizeImportedHtml, type HtmlBinding } from '../HtmlWidget';
import { CheckField, FileButton, PropertySection } from './fields';
import { TagPicker } from './TagPicker';

const CLOCK = '__ts';

/** The page an html widget shows, and the tags its properties are tied to. */
export function HtmlProperties({ widget, tags, areaId, onConfig }: {
    widget: SynopticWidget;
    tags: TagWithHierarchy[];
    areaId: number | null;
    onConfig: (patch: Record<string, unknown>) => void;
}) {
    const { t } = useTranslation();
    const tr = (key: string, options: Record<string, unknown> = {}) => t(`synopticEditor.${key}`, options);
    const [name, setName] = useState('');
    const source = String(widget.config?.htmlSource ?? '');
    const clock = widget.config?.tsProp;
    const bindings = (widget.config?.bindings as HtmlBinding[] | undefined) ?? [];
    const patch = (prop: string, change: Partial<HtmlBinding>) => bindings.map((b) => (b.prop === prop ? { ...b, ...change } : b));

    const load = async (file: File) => {
        const html = sanitizeImportedHtml(await file.text());
        const found = extractProps(html);
        // The tags already tied to a property stay tied when the page is
        // imported again, and so does what was added by hand. Leave to write
        // does not: it was given to the page that was there before.
        const next = found.map((prop) => ({ prop, tagId: bindings.find((b) => b.prop === prop)?.tagId ?? null }));
        onConfig({
            htmlSource: html,
            bindings: [...next, ...bindings.filter((b) => !found.includes(b.prop))],
            tsProp: found.includes('ts') ? 'ts' : (clock ?? ''),
        });
    };
    const add = () => {
        const prop = name.trim();
        if (!prop) return;
        if (!bindings.some((b) => b.prop === prop)) onConfig({ bindings: [...bindings, { prop, tagId: null }] });
        setName('');
    };

    return (
        <>
            <PropertySection title={tr('html_source')}>
                <FileButton accept=".html,.htm,text/html" label={tr('html_import')} onFile={(f) => void load(f)} />
                <p className="text-xs text-muted-foreground">
                    {source ? tr('html_loaded', { kb: Math.round(source.length / 1024) }) : tr('html_empty')}
                </p>
            </PropertySection>
            <PropertySection title={tr('html_props')}>
                {bindings.map((b) => (
                    <div key={b.prop} className="space-y-1">
                        <div className="flex items-end gap-1">
                            <div className="min-w-0 flex-1">
                                <TagPicker label={b.prop} tags={tags} areaId={areaId}
                                    value={clock === b.prop ? CLOCK : (b.tagId != null ? String(b.tagId) : 'none')}
                                    extraOptions={[{ value: CLOCK, label: tr('html_ts') }]}
                                    onChange={(v) => {
                                        if (v === CLOCK) { onConfig({ tsProp: b.prop }); return; }
                                        onConfig({
                                            bindings: patch(b.prop, { tagId: v === 'none' ? null : Number(v) }),
                                            ...(clock === b.prop ? { tsProp: '' } : {}),
                                        });
                                    }} />
                            </div>
                            <IconButton size="sm" icon={X} label={t('common.delete')} onClick={() => onConfig({
                                bindings: bindings.filter((x) => x.prop !== b.prop),
                                ...(clock === b.prop ? { tsProp: '' } : {}),
                            })} />
                        </div>
                        {b.tagId != null && clock !== b.prop && (
                            <CheckField label={tr('html_writable')} checked={b.writable === true} onChange={(v) => onConfig({ bindings: patch(b.prop, { writable: v }) })} />
                        )}
                    </div>
                ))}
                <div className="flex gap-1">
                    <Input className="h-8" value={name} placeholder={tr('html_new_prop')} aria-label={tr('html_new_prop')}
                        onChange={(e) => setName(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') add(); }} />
                    <IconButton size="sm" variant="outline" icon={Plus} label={t('common.add')} onClick={add} disabled={!name.trim()} />
                </div>
                <p className="text-xs text-muted-foreground">{tr('html_ts_hint')}</p>
            </PropertySection>
        </>
    );
}
