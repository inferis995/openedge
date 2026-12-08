import { useState } from 'react';
import { ReportCustomParams } from '@/components/custom-fields/ReportCustomParams';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useAuthStore } from '@/stores/useAuthStore';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Eye, Plus, Trash2 } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import {
    type Aggregate, type Calendar, type Definition, type ReportFormat, type Section, type SectionType, BUILDINGS_SECTIONS, ENERGY_SECTION_TYPES, MES_SECTIONS, newSection, reportsApi, saveBlob,
} from '@/api/reports';
import type { Site } from '@/types';
import type { TagWithHierarchy } from '@/types/trend';
import { showApiError } from '@/lib/api-error-handler';
import TagMultiPicker from './TagMultiPicker';
import { AGGREGATES, selectClass } from './shared';

const SECTION_TYPES: SectionType[] = ['table', 'chart', 'kpi', 'alarms', 'text', ...MES_SECTIONS, 'custom_records'];

export interface TemplateDraft {
    id?: number;
    name: string;
    description: string;
    definition: Definition;
}

/** The JSON params of a pack's section, checked when the field is left. */
function ParamsField({ value, onChange }: { value: Record<string, unknown> | undefined; onChange: (v: Record<string, unknown>) => void }) {
    const { t } = useTranslation();
    const [text, setText] = useState(() => JSON.stringify(value ?? {}));
    const [bad, setBad] = useState(false);
    return (
        <div className="space-y-1">
            <Label className="text-xs">{t('scheduledReports.editor.params')}</Label>
            <Input className={bad ? 'border-red-500 font-mono text-xs' : 'font-mono text-xs'} value={text}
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
            <p className="text-xs text-muted-foreground">{t('scheduledReports.editor.params_hint')}</p>
        </div>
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

/**
 * The template editor: title and header, the band calendar, and the
 * sections — each a table, a chart, KPI tiles, an alarm summary or text.
 */
export default function TemplateEditor({ draft, onChange, tags, sites, presets, calendars }: {
    draft: TemplateDraft;
    onChange: (d: TemplateDraft) => void;
    tags: TagWithHierarchy[];
    sites: Site[];
    presets: Record<string, { name: string; calendar: Calendar }>;
    calendars: { id: number; name: string; definition: Calendar }[];
}) {
    const { t } = useTranslation();
    const def = draft.definition;
    const [previewing, setPreviewing] = useState<ReportFormat | null>(null);
    const { user } = useAuthStore();
    const orgModules = useOrgModules(user?.org_id);
    const sectionTypes: SectionType[] = [
        ...(!orgModules || orgModules.has('energy') ? [...SECTION_TYPES, ...ENERGY_SECTION_TYPES] : SECTION_TYPES),
        ...BUILDINGS_SECTIONS.filter(b => !orgModules || orgModules.has(b.module)).map(b => b.type),
    ];
    const setDef = (d: Partial<Definition>) => onChange({ ...draft, definition: { ...def, ...d } });
    const setSection = (i: number, s: Partial<Section>) =>
        setDef({ sections: def.sections.map((x, j) => (j === i ? { ...x, ...s } : x)) });
    const move = (i: number, by: number) => {
        const s = [...def.sections];
        const [x] = s.splice(i, 1);
        s.splice(i + by, 0, x);
        setDef({ sections: s });
    };
    const bands = bandKeys(def.calendar, presets, calendars);

    const preview = async (format: ReportFormat) => {
        setPreviewing(format);
        try {
            const { blob, name } = await reportsApi.previewDefinition(def, { kind: 'day', offset: -1 }, format);
            saveBlob(blob, name);
        } catch (e) {
            showApiError(e, t('scheduledReports.preview_failed'));
        } finally {
            setPreviewing(null);
        }
    };

    const aggToggle = (i: number, a: Aggregate) => {
        const cur = def.sections[i].aggregates ?? [];
        setSection(i, { aggregates: cur.includes(a) ? cur.filter((x) => x !== a) : AGGREGATES.filter((x) => x === a || cur.includes(x)) });
    };

    return (
        <div className="space-y-4">
            <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                <div className="grid gap-1">
                    <Label>{t('scheduledReports.editor.name')}</Label>
                    <Input value={draft.name} onChange={(e) => onChange({ ...draft, name: e.target.value })} />
                </div>
                <div className="grid gap-1">
                    <Label>{t('scheduledReports.editor.title')}</Label>
                    <Input value={def.title} onChange={(e) => setDef({ title: e.target.value })} />
                </div>
                <div className="grid gap-1 md:col-span-2">
                    <Label>{t('scheduledReports.editor.description')}</Label>
                    <Input value={draft.description} onChange={(e) => onChange({ ...draft, description: e.target.value })} />
                </div>
                <div className="grid gap-1">
                    <Label>{t('scheduledReports.editor.subtitle')}</Label>
                    <Input value={def.header.subtitle ?? ''} onChange={(e) => setDef({ header: { ...def.header, subtitle: e.target.value } })} />
                </div>
                <div className="grid gap-1">
                    <Label>{t('scheduledReports.editor.site')}</Label>
                    <select className={selectClass} value={def.header.site_id ?? 0}
                        onChange={(e) => setDef({ header: { ...def.header, site_id: Number(e.target.value) || undefined } })}>
                        <option value={0}>{t('scheduledReports.editor.no_site')}</option>
                        {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                    </select>
                </div>
                <div className="grid gap-1">
                    <Label>{t('scheduledReports.editor.language')}</Label>
                    <select className={selectClass} value={def.language ?? 'it'} onChange={(e) => setDef({ language: e.target.value as 'it' | 'en' })}>
                        <option value="it">Italiano</option>
                        <option value="en">English</option>
                    </select>
                </div>
                <div className="grid gap-1">
                    <Label>{t('scheduledReports.editor.orientation')}</Label>
                    <select className={selectClass} value={def.orientation ?? 'portrait'}
                        onChange={(e) => setDef({ orientation: e.target.value as 'portrait' | 'landscape' })}>
                        <option value="portrait">{t('scheduledReports.editor.portrait')}</option>
                        <option value="landscape">{t('scheduledReports.editor.landscape')}</option>
                    </select>
                </div>
                <div className="grid gap-1 md:col-span-2">
                    <Label>{t('scheduledReports.editor.calendar')}</Label>
                    <select className={selectClass} value={def.calendar ?? ''} onChange={(e) => setDef({ calendar: e.target.value || undefined })}>
                        <option value="">{t('scheduledReports.editor.no_calendar')}</option>
                        {Object.entries(presets).map(([k, p]) => <option key={k} value={k}>{p.name}</option>)}
                        {calendars.map((c) => <option key={c.id} value={`calendar:${c.id}`}>{c.name}</option>)}
                    </select>
                    <p className="text-xs text-muted-foreground">{t('scheduledReports.editor.calendar_hint')}</p>
                </div>
                <label className="flex items-center gap-2 text-sm">
                    <Switch checked={def.header.show_organization} onCheckedChange={(v) => setDef({ header: { ...def.header, show_organization: v } })} />
                    {t('scheduledReports.editor.show_org')}
                </label>
                <label className="flex items-center gap-2 text-sm">
                    <Switch checked={def.header.show_logo} onCheckedChange={(v) => setDef({ header: { ...def.header, show_logo: v } })} />
                    {t('scheduledReports.editor.show_logo')}
                </label>
            </div>

            <div className="space-y-3">
                <h4 className="font-semibold text-sm">{t('scheduledReports.editor.sections')}</h4>
                {def.sections.map((s, i) => (
                    <div key={i} className="rounded-md border p-3 space-y-3 bg-muted/20">
                        <div className="flex items-center gap-2">
                            <span className="text-xs font-semibold uppercase text-muted-foreground w-24">{t(`scheduledReports.section.${s.type}`)}</span>
                            <Input className="h-8 flex-1" value={s.title ?? ''} placeholder={t('scheduledReports.editor.section_title')}
                                onChange={(e) => setSection(i, { title: e.target.value })} />
                            <Button variant="ghost" size="icon" className="size-7" disabled={i === 0} onClick={() => move(i, -1)} title={t('scheduledReports.editor.up')}><ArrowUp size={14} /></Button>
                            <Button variant="ghost" size="icon" className="size-7" disabled={i === def.sections.length - 1} onClick={() => move(i, 1)} title={t('scheduledReports.editor.down')}><ArrowDown size={14} /></Button>
                            <Button variant="ghost" size="icon" className="size-7" title={t('common.delete')}
                                onClick={() => setDef({ sections: def.sections.filter((_, j) => j !== i) })}><Trash2 size={14} /></Button>
                        </div>

                        {(MES_SECTIONS as string[]).includes(s.type) && (
                            <p className="text-xs text-muted-foreground">{t('scheduledReports.editor.mes_hint')}</p>
                        )}
                        {(s.type === 'custom_records' || s.type === 'mes_orders') && (
                            <ReportCustomParams type={s.type} value={s.params} onChange={(params) => setSection(i, { params })} />
                        )}

                        {(s.type === 'table' || s.type === 'chart') && (
                            <TagMultiPicker tags={tags} value={s.tags ?? []} onChange={(ids) => setSection(i, { tags: ids })} max={s.type === 'chart' ? 12 : 50} />
                        )}

                        {s.type === 'table' && (
                            <div className="flex flex-wrap items-center gap-3 text-sm">
                                {AGGREGATES.map((a) => (
                                    <label key={a} className="flex items-center gap-1">
                                        <input type="checkbox" className="accent-primary" checked={(s.aggregates ?? []).includes(a)} onChange={() => aggToggle(i, a)} />
                                        {t(`scheduledReports.agg.${a}`)}
                                    </label>
                                ))}
                                <label className="flex items-center gap-2">
                                    <Switch checked={!!s.by_band} disabled={!def.calendar} onCheckedChange={(v) => setSection(i, { by_band: v })} />
                                    {t('scheduledReports.editor.by_band')}
                                </label>
                                <label className="flex items-center gap-1">
                                    {t('scheduledReports.editor.decimals')}
                                    <Input type="number" min={0} max={6} className="h-8 w-16" value={s.decimals ?? ''}
                                        onChange={(e) => setSection(i, { decimals: e.target.value === '' ? undefined : Number(e.target.value) })} />
                                </label>
                            </div>
                        )}

                        {s.type === 'chart' && (
                            <div className="flex flex-wrap items-center gap-3 text-sm">
                                <select className={selectClass} value={s.chart} onChange={(e) => setSection(i, { chart: e.target.value as 'line' | 'bar' })}>
                                    <option value="line">{t('scheduledReports.editor.line')}</option>
                                    <option value="bar">{t('scheduledReports.editor.bar')}</option>
                                </select>
                                <select className={selectClass} value={s.aggregate} onChange={(e) => setSection(i, { aggregate: e.target.value as Aggregate })}>
                                    {AGGREGATES.map((a) => <option key={a} value={a}>{t(`scheduledReports.agg.${a}`)}</option>)}
                                </select>
                                <select className={selectClass} value={s.interval} onChange={(e) => setSection(i, { interval: e.target.value as 'auto' | 'hour' | 'day' })}>
                                    <option value="auto">{t('scheduledReports.editor.interval_auto')}</option>
                                    <option value="hour">{t('scheduledReports.editor.interval_hour')}</option>
                                    <option value="day">{t('scheduledReports.editor.interval_day')}</option>
                                </select>
                                {s.chart === 'bar' && (
                                    <label className="flex items-center gap-2">
                                        <Switch checked={!!s.stacked} onCheckedChange={(v) => setSection(i, { stacked: v })} />
                                        {t('scheduledReports.editor.stacked')}
                                    </label>
                                )}
                            </div>
                        )}

                        {s.type === 'kpi' && (
                            <div className="space-y-2">
                                {(s.tiles ?? []).map((tile, k) => {
                                    const setTile = (p: Partial<typeof tile>) =>
                                        setSection(i, { tiles: (s.tiles ?? []).map((x, j) => (j === k ? { ...x, ...p } : x)) });
                                    return (
                                        <div key={k} className="grid grid-cols-2 md:grid-cols-6 gap-2 items-center">
                                            <Input className="h-8 md:col-span-2" placeholder={t('scheduledReports.editor.tile_label')} value={tile.label}
                                                onChange={(e) => setTile({ label: e.target.value })} />
                                            <select className={selectClass} value={tile.tag_id} onChange={(e) => setTile({ tag_id: Number(e.target.value) })}>
                                                <option value={0}>{t('scheduledReports.editor.pick_tag')}</option>
                                                {tags.map((x) => <option key={x.id} value={x.id}>{x.alias || x.code}</option>)}
                                            </select>
                                            <select className={selectClass} value={tile.aggregate} onChange={(e) => setTile({ aggregate: e.target.value as Aggregate })}>
                                                {AGGREGATES.map((a) => <option key={a} value={a}>{t(`scheduledReports.agg.${a}`)}</option>)}
                                            </select>
                                            <select className={selectClass} value={tile.band ?? ''} disabled={bands.length === 0}
                                                onChange={(e) => setTile({ band: e.target.value || undefined })}>
                                                <option value="">{t('scheduledReports.editor.whole_period')}</option>
                                                {bands.map((b) => <option key={b} value={b}>{b}</option>)}
                                            </select>
                                            <div className="flex gap-1">
                                                <Input className="h-8" placeholder={t('scheduledReports.editor.unit')} value={tile.unit ?? ''}
                                                    onChange={(e) => setTile({ unit: e.target.value })} />
                                                <Button variant="ghost" size="icon" className="size-8" title={t('common.delete')}
                                                    onClick={() => setSection(i, { tiles: (s.tiles ?? []).filter((_, j) => j !== k) })}><Trash2 size={14} /></Button>
                                            </div>
                                        </div>
                                    );
                                })}
                                <Button variant="outline" size="sm" className="gap-1"
                                    onClick={() => setSection(i, { tiles: [...(s.tiles ?? []), { label: '', tag_id: 0, aggregate: 'avg' }] })}>
                                    <Plus size={14} /> {t('scheduledReports.editor.add_tile')}
                                </Button>
                            </div>
                        )}

                        {s.type === 'alarms' && (
                            <div className="flex flex-wrap items-center gap-3 text-sm">
                                {['critical', 'warning', 'info'].map((sv) => (
                                    <label key={sv} className="flex items-center gap-1">
                                        <input type="checkbox" className="accent-primary" checked={(s.severities ?? []).includes(sv)}
                                            onChange={() => {
                                                const cur = s.severities ?? [];
                                                setSection(i, { severities: cur.includes(sv) ? cur.filter((x) => x !== sv) : [...cur, sv] });
                                            }} />
                                        {t(`scheduledReports.severity.${sv}`)}
                                    </label>
                                ))}
                                <span className="text-xs text-muted-foreground">{t('scheduledReports.editor.severities_hint')}</span>
                                <label className="flex items-center gap-1">
                                    {t('scheduledReports.editor.top')}
                                    <Input type="number" min={0} max={100} className="h-8 w-16" value={s.top ?? 10} onChange={(e) => setSection(i, { top: Number(e.target.value) })} />
                                </label>
                                <label className="flex items-center gap-2">
                                    <Switch checked={!!s.list} onCheckedChange={(v) => setSection(i, { list: v })} />
                                    {t('scheduledReports.editor.list_alarms')}
                                </label>
                                {s.list && (
                                    <label className="flex items-center gap-1">
                                        {t('scheduledReports.editor.limit')}
                                        <Input type="number" min={1} max={1000} className="h-8 w-20" value={s.limit ?? 50} onChange={(e) => setSection(i, { limit: Number(e.target.value) })} />
                                    </label>
                                )}
                            </div>
                        )}

                        {(ENERGY_SECTION_TYPES as string[]).includes(s.type) && (
                            <ParamsField value={s.params} onChange={(params) => setSection(i, { params })} />
                        )}

                        {s.type === 'text' && (
                            <div className="space-y-1">
                                <Textarea rows={3} value={s.text ?? ''} onChange={(e) => setSection(i, { text: e.target.value })} />
                                <p className="text-xs text-muted-foreground">{t('scheduledReports.editor.text_hint', { organization: '{{organization}}', site: '{{site}}', period: '{{period}}' })}</p>
                            </div>
                        )}
                    </div>
                ))}
                <div className="flex flex-wrap gap-2">
                    {sectionTypes.map((ty) => (
                        <Button key={ty} variant="outline" size="sm" className="gap-1" onClick={() => setDef({ sections: [...def.sections, newSection(ty)] })}>
                            <Plus size={14} /> {t(`scheduledReports.section.${ty}`)}
                        </Button>
                    ))}
                </div>
            </div>

            <div className="flex flex-wrap items-center gap-2 border-t pt-3">
                <span className="text-xs text-muted-foreground">{t('scheduledReports.editor.preview_hint')}</span>
                <Button variant="outline" size="sm" className="gap-1" disabled={previewing !== null} onClick={() => void preview('pdf')}>
                    <Eye size={14} /> {previewing === 'pdf' ? t('reportsPage.preparing') : t('scheduledReports.preview_pdf')}
                </Button>
                <Button variant="outline" size="sm" className="gap-1" disabled={previewing !== null} onClick={() => void preview('xlsx')}>
                    <Eye size={14} /> {previewing === 'xlsx' ? t('reportsPage.preparing') : t('scheduledReports.preview_xlsx')}
                </Button>
            </div>
        </div>
    );
}
