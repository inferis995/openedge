import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Plus, Trash2 } from '@/components/icons';

import {
    BUILDINGS_SECTIONS, ENERGY_SECTION_TYPES, MES_SECTIONS, newSection,
    type Aggregate, type Calendar, type Definition, type Section, type SectionType, type Tile,
} from '@/api/reports';
import { ReportCustomParams } from '@/components/custom-fields/ReportCustomParams';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
    DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { useOrgModules } from '@/hooks/useOrgModules';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import type { Site } from '@/types';
import type { TagWithHierarchy } from '@/types/trend';
import { AGGREGATES, sectionName, templateProblems } from './shared';
import TagMultiPicker from './TagMultiPicker';

// The server's own section on how the alarm system behaves (ISA-18.2): it has no settings.
const sectionOf = (type: SectionType): Section => (type === 'alarm_kpi' ? { type, title: '' } : newSection(type));

export interface TemplateDraft {
    id?: number;
    name: string;
    description: string;
    definition: Definition;
}

/** The JSON params of a pack's section, checked when the field is left. */
function ParamsField({ id, value, onChange }: { id: string; value: Record<string, unknown> | undefined; onChange: (v: Record<string, unknown>) => void }) {
    const { t } = useTranslation();
    const [text, setText] = useState(() => JSON.stringify(value ?? {}));
    const [bad, setBad] = useState(false);
    return (
        <Field label={t('scheduledReports.editor.params')} htmlFor={id} hint={t('scheduledReports.editor.params_hint')}
            error={bad ? t('scheduledReports.editor.params_bad') : undefined}>
            <Input id={id} className="font-mono" value={text} aria-invalid={bad}
                onChange={(e) => setText(e.target.value)}
                onBlur={() => {
                    try {
                        const v = JSON.parse(text || '{}');
                        setBad(false);
                        onChange(v);
                    } catch {
                        setBad(true);
                    }
                }} />
        </Field>
    );
}

/** The bands of the calendar a template names, for the band pickers. */
function bandKeys(ref: string | undefined, presets: Record<string, { calendar: Calendar }>, calendars: { id: number; definition: Calendar }[]): string[] {
    if (!ref) return [];
    const preset = presets[ref];
    if (preset) return preset.calendar.bands.map((b) => b.key);
    const id = Number(ref.replace('calendar:', ''));
    return calendars.find((c) => c.id === id)?.definition.bands.map((b) => b.key) ?? [];
}

const Tick = ({ checked, onChange, children }: { checked: boolean; onChange: () => void; children: ReactNode }) => (
    <label className="flex items-center gap-2 text-sm">
        <Checkbox checked={checked} onCheckedChange={onChange} />{children}
    </label>
);

const Toggle = ({ checked, onChange, disabled, children }: { checked: boolean; onChange: (v: boolean) => void; disabled?: boolean; children: ReactNode }) => (
    <label className="flex min-h-9 items-center gap-3 text-sm">
        <Switch checked={checked} disabled={disabled} onCheckedChange={onChange} />{children}
    </label>
);

/** The figures of a KPI section, one per line: name, tag, what to compute, over which band. */
function TilesTable({ tiles, tags, bands, onChange }: { tiles: Tile[]; tags: TagWithHierarchy[]; bands: string[]; onChange: (t: Tile[]) => void }) {
    const { t } = useTranslation();
    const cols = 'md:grid-cols-[minmax(0,1.3fr)_minmax(0,1.3fr)_9rem_8.5rem_4.5rem_2.25rem]';
    const heads = ['tile_label', 'tile_tag', 'tile_value', 'tile_band', 'unit'].map((k) => t(`scheduledReports.editor.${k}`));
    return (
        <div className="space-y-2">
            {tiles.length > 0 && (
                <div aria-hidden className={`hidden gap-2 text-xs font-semibold text-muted-foreground md:grid ${cols}`}>
                    {heads.map((h) => <span key={h}>{h}</span>)}
                </div>
            )}
            {tiles.map((tile, k) => {
                const set = (p: Partial<Tile>) => onChange(tiles.map((x, j) => (j === k ? { ...x, ...p } : x)));
                return (
                    <div key={k} className={`grid grid-cols-2 gap-2 max-md:border-b max-md:pb-3 ${cols}`}>
                        <Input className="max-md:col-span-2" placeholder={heads[0]} aria-label={heads[0]} value={tile.label} onChange={(e) => set({ label: e.target.value })} />
                        <NativeSelect className="max-md:col-span-2" aria-label={heads[1]} value={tile.tag_id} onChange={(e) => set({ tag_id: Number(e.target.value) })}>
                            <option value={0}>{t('scheduledReports.editor.pick_tag')}</option>
                            {tags.map((x) => <option key={x.id} value={x.id}>{x.alias || x.code}</option>)}
                        </NativeSelect>
                        <NativeSelect aria-label={heads[2]} value={tile.aggregate} onChange={(e) => set({ aggregate: e.target.value as Aggregate })}>
                            {AGGREGATES.map((a) => <option key={a} value={a}>{t(`scheduledReports.agg.${a}`)}</option>)}
                        </NativeSelect>
                        <NativeSelect aria-label={heads[3]} value={tile.band ?? ''} disabled={bands.length === 0} onChange={(e) => set({ band: e.target.value || undefined })}>
                            <option value="">{t('scheduledReports.editor.whole_period')}</option>
                            {bands.map((b) => <option key={b} value={b}>{b}</option>)}
                        </NativeSelect>
                        <Input placeholder={heads[4]} aria-label={heads[4]} value={tile.unit ?? ''} onChange={(e) => set({ unit: e.target.value })} />
                        <IconButton icon={Trash2} label={t('common.delete')} className="max-md:justify-self-end" onClick={() => onChange(tiles.filter((_, j) => j !== k))} />
                    </div>
                );
            })}
            <Button variant="outline" size="sm" onClick={() => onChange([...tiles, { label: '', tag_id: 0, aggregate: 'avg' }])}>
                <Plus size={16} aria-hidden /> {t('scheduledReports.editor.add_tile')}
            </Button>
        </div>
    );
}

/** The settings of one section, by its type. */
function SectionBody({ s, id, tags, bands, hasCalendar, onChange }: {
    s: Section; id: string; tags: TagWithHierarchy[]; bands: string[]; hasCalendar: boolean; onChange: (p: Partial<Section>) => void;
}) {
    const { t } = useTranslation();
    const aggregates = s.aggregates ?? [];
    const severities = s.severities ?? [];
    switch (s.type) {
        case 'table':
            return (
                <div className="space-y-4">
                    <TagMultiPicker tags={tags} value={s.tags ?? []} onChange={(ids) => onChange({ tags: ids })} max={50} />
                    <div className="space-y-2" role="group" aria-label={t('scheduledReports.editor.columns')}>
                        <p className="text-sm font-medium">{t('scheduledReports.editor.columns')}</p>
                        <div className="flex flex-wrap gap-x-5 gap-y-2">
                            {AGGREGATES.map((a) => (
                                <Tick key={a} checked={aggregates.includes(a)} onChange={() => onChange({
                                    aggregates: aggregates.includes(a) ? aggregates.filter((x) => x !== a) : AGGREGATES.filter((x) => x === a || aggregates.includes(x)),
                                })}>{t(`scheduledReports.agg.${a}`)}</Tick>
                            ))}
                        </div>
                    </div>
                    <div className="flex flex-wrap items-end gap-x-8 gap-y-3">
                        <Field label={t('scheduledReports.editor.decimals')} htmlFor={`${id}-dec`}>
                            <Input id={`${id}-dec`} type="number" min={0} max={6} className="w-20" value={s.decimals ?? ''}
                                onChange={(e) => onChange({ decimals: e.target.value === '' ? undefined : Number(e.target.value) })} />
                        </Field>
                        <Toggle checked={!!s.by_band} disabled={!hasCalendar} onChange={(v) => onChange({ by_band: v })}>
                            <span>
                                {t('scheduledReports.editor.by_band')}
                                {!hasCalendar && <span className="block text-xs text-muted-foreground">{t('scheduledReports.editor.by_band_needs')}</span>}
                            </span>
                        </Toggle>
                    </div>
                </div>
            );
        case 'chart':
            return (
                <div className="space-y-4">
                    <TagMultiPicker tags={tags} value={s.tags ?? []} onChange={(ids) => onChange({ tags: ids })} max={12} />
                    <div className="flex flex-wrap items-end gap-x-4 gap-y-3">
                        <Field label={t('scheduledReports.editor.drawn_as')} htmlFor={`${id}-chart`}>
                            <NativeSelect id={`${id}-chart`} value={s.chart} onChange={(e) => onChange({ chart: e.target.value as 'line' | 'bar' })}>
                                <option value="line">{t('scheduledReports.editor.line')}</option>
                                <option value="bar">{t('scheduledReports.editor.bar')}</option>
                            </NativeSelect>
                        </Field>
                        <Field label={t('scheduledReports.editor.tile_value')} htmlFor={`${id}-agg`}>
                            <NativeSelect id={`${id}-agg`} value={s.aggregate} onChange={(e) => onChange({ aggregate: e.target.value as Aggregate })}>
                                {AGGREGATES.map((a) => <option key={a} value={a}>{t(`scheduledReports.agg.${a}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('scheduledReports.editor.step')} htmlFor={`${id}-step`}>
                            <NativeSelect id={`${id}-step`} value={s.interval} onChange={(e) => onChange({ interval: e.target.value as 'auto' | 'hour' | 'day' })}>
                                <option value="auto">{t('scheduledReports.editor.interval_auto')}</option>
                                <option value="hour">{t('scheduledReports.editor.interval_hour')}</option>
                                <option value="day">{t('scheduledReports.editor.interval_day')}</option>
                            </NativeSelect>
                        </Field>
                        {s.chart === 'bar' && <Toggle checked={!!s.stacked} onChange={(v) => onChange({ stacked: v })}>{t('scheduledReports.editor.stacked')}</Toggle>}
                    </div>
                </div>
            );
        case 'kpi':
            return <TilesTable tiles={s.tiles ?? []} tags={tags} bands={bands} onChange={(tiles) => onChange({ tiles })} />;
        case 'alarms':
            return (
                <div className="space-y-4">
                    <div className="space-y-2" role="group" aria-label={t('scheduledReports.editor.severities')}>
                        <p className="text-sm font-medium">{t('scheduledReports.editor.severities')} <span className="font-normal text-muted-foreground">({t('scheduledReports.editor.severities_hint')})</span></p>
                        <div className="flex flex-wrap gap-x-5 gap-y-2">
                            {['critical', 'warning', 'info'].map((sv) => (
                                <Tick key={sv} checked={severities.includes(sv)}
                                    onChange={() => onChange({ severities: severities.includes(sv) ? severities.filter((x) => x !== sv) : [...severities, sv] })}>
                                    {t(`scheduledReports.severity.${sv}`)}
                                </Tick>
                            ))}
                        </div>
                    </div>
                    <div className="flex flex-wrap items-end gap-x-8 gap-y-3">
                        <Field label={t('scheduledReports.editor.top')} htmlFor={`${id}-top`}>
                            <Input id={`${id}-top`} type="number" min={0} max={100} className="w-20" value={s.top ?? 10} onChange={(e) => onChange({ top: Number(e.target.value) })} />
                        </Field>
                        <Toggle checked={!!s.list} onChange={(v) => onChange({ list: v })}>{t('scheduledReports.editor.list_alarms')}</Toggle>
                        {s.list && (
                            <Field label={t('scheduledReports.editor.limit')} htmlFor={`${id}-limit`}>
                                <Input id={`${id}-limit`} type="number" min={1} max={1000} className="w-24" value={s.limit ?? 50} onChange={(e) => onChange({ limit: Number(e.target.value) })} />
                            </Field>
                        )}
                    </div>
                </div>
            );
        case 'text':
            return (
                <Field label={t('scheduledReports.section.text')} htmlFor={`${id}-text`}
                    hint={t('scheduledReports.editor.text_hint', { organization: '{{organization}}', site: '{{site}}', period: '{{period}}' })}>
                    <Textarea id={`${id}-text`} rows={3} value={s.text ?? ''} onChange={(e) => onChange({ text: e.target.value })} />
                </Field>
            );
    }
    return (
        <>
            {(MES_SECTIONS as string[]).includes(s.type) && <p className="text-sm text-muted-foreground">{t('scheduledReports.editor.mes_hint')}</p>}
            {(s.type === 'custom_records' || s.type === 'mes_orders') && (
                <ReportCustomParams type={s.type} value={s.params} onChange={(params) => onChange({ params })} />
            )}
            {(ENERGY_SECTION_TYPES as string[]).includes(s.type) && (
                <ParamsField id={`${id}-params`} value={s.params} onChange={(params) => onChange({ params })} />
            )}
        </>
    );
}

/**
 * The template editor: what the document says about itself, then its
 * sections in the order they are printed.
 */
export default function TemplateEditor({ draft, onChange, checked, tags, sites, presets, calendars }: {
    draft: TemplateDraft;
    onChange: (d: TemplateDraft) => void;
    /** What was asked of the draft and could not be done: what is missing is marked. */
    checked: 'save' | 'print' | null;
    tags: TagWithHierarchy[];
    sites: Site[];
    presets: Record<string, { name: string; calendar: Calendar }>;
    calendars: { id: number; name: string; definition: Calendar }[];
}) {
    const { t } = useTranslation();
    const def = draft.definition;
    const { user } = useAuthStore();
    const orgModules = useOrgModules(user?.org_id);
    const groups: { key: string; types: SectionType[] }[] = [
        { key: 'data', types: ['table', 'chart', 'kpi', 'text', 'custom_records'] },
        { key: 'alarms', types: ['alarms', 'alarm_kpi'] },
        { key: 'production', types: [...MES_SECTIONS] },
        { key: 'energy', types: !orgModules || orgModules.has('energy') ? [...ENERGY_SECTION_TYPES] : [] },
        { key: 'buildings', types: BUILDINGS_SECTIONS.filter((b) => !orgModules || orgModules.has(b.module)).map((b) => b.type) },
    ];
    const setDef = (d: Partial<Definition>) => onChange({ ...draft, definition: { ...def, ...d } });
    const setHeader = (h: Partial<Definition['header']>) => setDef({ header: { ...def.header, ...h } });
    const setSection = (i: number, s: Partial<Section>) =>
        setDef({ sections: def.sections.map((x, j) => (j === i ? { ...x, ...s } : x)) });
    const move = (i: number, by: number) => {
        const s = [...def.sections];
        const [x] = s.splice(i, 1);
        s.splice(i + by, 0, x);
        setDef({ sections: s });
    };
    const bands = bandKeys(def.calendar, presets, calendars);
    const problems = templateProblems(draft.name, def);
    const noName = checked === 'save' && problems.name;
    const noTitle = !!checked && problems.title;

    return (
        <div className="space-y-6">
            <div className="grid gap-4 sm:grid-cols-2 md:grid-cols-6">
                <Field label={t('scheduledReports.editor.name')} htmlFor="tpl-name" className="md:col-span-3" error={noName && t('scheduledReports.editor.need.name')}>
                    <Input id="tpl-name" value={draft.name} aria-invalid={noName} onChange={(e) => onChange({ ...draft, name: e.target.value })} />
                </Field>
                <Field label={t('scheduledReports.editor.description')} htmlFor="tpl-desc" optional className="md:col-span-3">
                    <Input id="tpl-desc" value={draft.description} onChange={(e) => onChange({ ...draft, description: e.target.value })} />
                </Field>
                <Field label={t('scheduledReports.editor.title')} htmlFor="tpl-title" className="md:col-span-3" error={noTitle && t('scheduledReports.editor.need.title')}>
                    <Input id="tpl-title" value={def.title} maxLength={200} aria-invalid={noTitle} onChange={(e) => setDef({ title: e.target.value })} />
                </Field>
                <Field label={t('scheduledReports.editor.subtitle')} htmlFor="tpl-sub" optional className="md:col-span-3">
                    <Input id="tpl-sub" value={def.header.subtitle ?? ''} onChange={(e) => setHeader({ subtitle: e.target.value })} />
                </Field>
                <Field label={t('scheduledReports.editor.site')} htmlFor="tpl-site" className="md:col-span-2">
                    <NativeSelect id="tpl-site" className="w-full" value={def.header.site_id ?? 0} onChange={(e) => setHeader({ site_id: Number(e.target.value) || undefined })}>
                        <option value={0}>{t('scheduledReports.editor.no_site')}</option>
                        {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                    </NativeSelect>
                </Field>
                <Field label={t('scheduledReports.editor.language')} htmlFor="tpl-lang" className="md:col-span-2">
                    <NativeSelect id="tpl-lang" className="w-full" value={def.language ?? 'it'} onChange={(e) => setDef({ language: e.target.value as 'it' | 'en' })}>
                        <option value="it">Italiano</option>
                        <option value="en">English</option>
                    </NativeSelect>
                </Field>
                <Field label={t('scheduledReports.editor.orientation')} htmlFor="tpl-orient" className="md:col-span-2">
                    <NativeSelect id="tpl-orient" className="w-full" value={def.orientation ?? 'portrait'}
                        onChange={(e) => setDef({ orientation: e.target.value as 'portrait' | 'landscape' })}>
                        <option value="portrait">{t('scheduledReports.editor.portrait')}</option>
                        <option value="landscape">{t('scheduledReports.editor.landscape')}</option>
                    </NativeSelect>
                </Field>
                <Field label={t('scheduledReports.editor.calendar')} htmlFor="tpl-cal" hint={t('scheduledReports.editor.calendar_hint')} className="md:col-span-3">
                    <NativeSelect id="tpl-cal" className="w-full" value={def.calendar ?? ''} onChange={(e) => setDef({ calendar: e.target.value || undefined })}>
                        <option value="">{t('scheduledReports.editor.no_calendar')}</option>
                        {Object.entries(presets).map(([k, p]) => <option key={k} value={k}>{p.name}</option>)}
                        {calendars.map((c) => <option key={c.id} value={`calendar:${c.id}`}>{c.name}</option>)}
                    </NativeSelect>
                </Field>
                <div className="flex flex-col justify-center md:col-span-3 md:pt-3">
                    <Toggle checked={def.header.show_organization} onChange={(v) => setHeader({ show_organization: v })}>{t('scheduledReports.editor.show_org')}</Toggle>
                    <Toggle checked={def.header.show_logo} onChange={(v) => setHeader({ show_logo: v })}>{t('scheduledReports.editor.show_logo')}</Toggle>
                </div>
            </div>

            <section className="space-y-3 border-t pt-4">
                <div className="flex items-center justify-between gap-3">
                    <h3 className="text-base font-semibold">{t('scheduledReports.editor.sections')}</h3>
                    <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                            <Button variant="outline" size="sm"><Plus size={16} aria-hidden /> {t('scheduledReports.editor.add_section')}</Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end" className="max-h-[min(28rem,var(--radix-dropdown-menu-content-available-height))] min-w-64 overflow-y-auto">
                            {groups.filter((g) => g.types.length > 0).map((g) => (
                                <div key={g.key} className="border-b py-1 last:border-b-0">
                                    <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">{t(`scheduledReports.editor.group_${g.key}`)}</DropdownMenuLabel>
                                    {g.types.map((ty) => (
                                        <DropdownMenuItem key={ty} onSelect={() => setDef({ sections: [...def.sections, sectionOf(ty)] })}>{sectionName(ty, t)}</DropdownMenuItem>
                                    ))}
                                </div>
                            ))}
                        </DropdownMenuContent>
                    </DropdownMenu>
                </div>
                {def.sections.length === 0 ? (
                    <p role={checked ? 'alert' : undefined} data-missing={!!checked}
                        className={cn('rounded-md border border-dashed px-4 py-8 text-center text-sm', checked ? 'border-status-critical font-medium text-status-critical' : 'text-muted-foreground')}>
                        {t('scheduledReports.editor.no_sections')}
                    </p>
                ) : (
                    <ol className="divide-y rounded-md border">
                        {def.sections.map((s, i) => (
                            <li key={i} className="space-y-4 p-4">
                                <div className="flex items-center gap-1">
                                    <p className="min-w-0 flex-1 truncate text-sm font-semibold">
                                        <span className="mr-2 text-muted-foreground">{i + 1}</span>{sectionName(s.type, t)}
                                    </p>
                                    <IconButton size="sm" icon={ArrowUp} disabled={i === 0} onClick={() => move(i, -1)} label={t('scheduledReports.editor.up')} />
                                    <IconButton size="sm" icon={ArrowDown} disabled={i === def.sections.length - 1} onClick={() => move(i, 1)} label={t('scheduledReports.editor.down')} />
                                    <IconButton size="sm" icon={Trash2} label={t('common.delete')} onClick={() => setDef({ sections: def.sections.filter((_, j) => j !== i) })} />
                                </div>
                                <Field label={t('scheduledReports.editor.section_title')} htmlFor={`tpl-s${i}-title`} optional className="max-w-xl">
                                    <Input id={`tpl-s${i}-title`} value={s.title ?? ''} onChange={(e) => setSection(i, { title: e.target.value })} />
                                </Field>
                                <SectionBody s={s} id={`tpl-s${i}`} tags={tags} bands={bands} hasCalendar={!!def.calendar} onChange={(p) => setSection(i, p)} />
                                {checked && problems.sections[i] && (
                                    <p role="alert" data-missing="true" className="text-xs font-medium text-status-critical">{t(`scheduledReports.editor.need.${problems.sections[i]}`)}</p>
                                )}
                            </li>
                        ))}
                    </ol>
                )}
            </section>
        </div>
    );
}
