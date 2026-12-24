import { useMemo, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { History } from '@/components/icons';
import {
    customFieldsApi, FIELD_TYPES, type CustomEntityInfo, type CustomFieldDef, type CustomFieldInput as FieldBody, type CustomFieldType,
    type CustomRole,
} from '@/api/customFields';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { checkValue, keyFromLabel, MEMBER_WRITES, type ClientError } from '@/lib/customFields';
import { cn } from '@/lib/utils';
import { CustomFieldInput } from './CustomFieldInput';
import { CustomFieldsForm } from './CustomFieldsForm';
import { OptionListEditor } from './OptionListEditor';
import { NativeSelect } from '@/components/ui/native-select';

type Draft = FieldBody & { id?: number; version?: number };

const blank = (entity: CustomEntityInfo['key']): Draft => ({
    entity, key: '', label: '', label_en: '', help: '', help_en: '', type: 'text', required: false, default: undefined,
    unit: '', decimals: null, min: null, max: null, regex: '', options: [], link_entity: '', visible_roles: [], editable_roles: [],
    locked_states: [], section: '',
});

function draftOf(d: CustomFieldDef): Draft {
    return {
        id: d.id, version: d.version, entity: d.entity, key: d.key, label: d.label, label_en: d.label_en ?? '', help: d.help ?? '',
        help_en: d.help_en ?? '', type: d.type, required: d.required, default: d.default, unit: d.unit ?? '', decimals: d.decimals ?? null,
        min: d.min ?? null, max: d.max ?? null, regex: d.regex ?? '', options: d.options ? d.options.map((o) => ({ ...o })) : [],
        link_entity: d.link_entity ?? '', visible_roles: [...d.visible_roles], editable_roles: [...d.editable_roles],
        locked_states: [...d.locked_states], section: d.section ?? '',
    };
}

/** What a type's rules are: bounds of a value, of a length, of a count. */
const boundsOf = (t: CustomFieldType): 'value' | 'length' | 'count' | null =>
    t === 'number' || t === 'integer' ? 'value' : t === 'text' || t === 'long_text' ? 'length' : t === 'multi_choice' ? 'count' : null;

/**
 * Creating or changing a field: on the left what it is (label, type, rules,
 * options, who sees and changes it, the states that lock it), on the right
 * how it will look in a form, live, with its rules at work.
 */
export function FieldEditorDialog({ open, onOpenChange, entity, field, usage, sections, linkTargets, onSaved }: {
    open: boolean;
    onOpenChange: (v: boolean) => void;
    entity: CustomEntityInfo;
    /** The field to change; none: a new one. */
    field?: CustomFieldDef | null;
    /** How many records have a value (the type is then fixed). */
    usage: number;
    sections: string[];
    linkTargets: CustomEntityInfo[];
    onSaved: (d: CustomFieldDef) => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language || 'it';
    const [d, setD] = useState<Draft>(() => (field ? draftOf(field) : blank(entity.key)));
    const [keyTouched, setKeyTouched] = useState(!!field);
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [previewRole, setPreviewRole] = useState<CustomRole>('admin');
    const [previewValue, setPreviewValue] = useState<Record<string, unknown>>({});
    const [showHistory, setShowHistory] = useState(false);
    const editing = !!field;
    const set = (p: Partial<Draft>) => setD((prev) => ({ ...prev, ...p }));
    const bounds = boundsOf(d.type);
    const operatorsDefault = MEMBER_WRITES.includes(entity.key);
    const usedValues = useMemo(() => new Set(editing && usage > 0 ? (field?.options ?? []).map((o) => o.value) : []), [editing, usage, field]);
    const history = useQuery({
        queryKey: ['custom-field-history', field?.id],
        queryFn: () => customFieldsApi.history(field?.id as number),
        enabled: showHistory && !!field,
    });

    const save = useMutation({
        mutationFn: () => {
            const body: FieldBody = {
                ...d, expect_version: d.version,
                decimals: d.type === 'number' && d.decimals !== null && d.decimals !== undefined ? d.decimals : null,
                options: d.type === 'choice' || d.type === 'multi_choice' ? d.options : undefined,
                link_entity: d.type === 'link' ? d.link_entity : '',
                default: d.default === '' ? null : d.default,
            };
            delete (body as Draft).id;
            delete (body as Draft).version;
            return field ? customFieldsApi.update(field.id, body) : customFieldsApi.create(body);
        },
        onSuccess: (out) => {
            onSaved(out);
            onOpenChange(false);
        },
        onError: (e) => {
            const msg = (e as { response?: { data?: { error?: string } } })?.response?.data?.error ?? '';
            const which = /^(\w+):/.exec(msg)?.[1];
            if (which) setErrors({ [which]: msg.slice(which.length + 1).trim() });
            else showApiError(e, t('customFields.settings.save_failed'));
        },
    });

    const submit = () => {
        const e: Record<string, string> = {};
        if (!d.label.trim()) e.label = t('customFields.err.required');
        if (!/^[a-z][a-z0-9_]{0,39}$/.test(d.key)) e.key = t('customFields.settings.key_rule');
        if ((d.type === 'choice' || d.type === 'multi_choice') && !(d.options ?? []).some((o) => o.label.trim())) e.options = t('customFields.settings.options_needed');
        if (d.type === 'link' && !d.link_entity) e.link_entity = t('customFields.err.required');
        if (d.min !== null && d.max !== null && d.min !== undefined && d.max !== undefined && d.min > d.max) e.max = t('customFields.settings.min_over_max');
        if (d.regex) {
            try { new RegExp(d.regex); } catch { e.regex = t('customFields.settings.regex_bad'); }
        }
        setErrors(e);
        if (Object.keys(e).length === 0) save.mutate();
    };

    // The field as it will be: what the preview renders.
    const preview: CustomFieldDef = useMemo(() => ({
        ...d, id: d.id ?? 0, position: 0, version: d.version ?? 1, created_at: '', updated_at: '',
        key: d.key || 'anteprima', label: d.label || t('customFields.settings.preview_label'),
        options: (d.options ?? []).filter((o) => o.label.trim()).map((o) => ({ ...o, value: o.value || o.label })),
        link_entity: d.link_entity || undefined,
    } as CustomFieldDef), [d, t]);

    const num = (v: string) => (v.trim() === '' ? null : Number(v.replace(',', '.')));
    const err = (k: string) => errors[k] && <p className="text-xs text-status-critical">{errors[k]}</p>;
    // The rules at work on what is typed in the preview.
    const touched = preview.key in previewValue;
    const previewError = touched ? checkValue(preview, previewValue[preview.key]) : null;
    const fieldErrorsPreview: Record<string, ClientError> = previewError ? { [preview.key]: previewError } : {};

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-h-[92vh] max-w-5xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{editing ? t('customFields.settings.edit_title', { label: field?.label }) : t('customFields.settings.new_title')}</DialogTitle>
                    <DialogDescription>{t('customFields.settings.editor_desc', { entity: lang.startsWith('en') ? entity.name.en : entity.name.it })}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_320px]">
                    <div className="space-y-5">
                        <div className="grid gap-4 sm:grid-cols-2">
                            <div className="grid gap-1.5">
                                <Label htmlFor="cfe-label">{t('customFields.settings.label')}</Label>
                                <Input id="cfe-label" autoFocus value={d.label} maxLength={80} placeholder={t('customFields.settings.label_ph')}
                                    onChange={(e) => set({ label: e.target.value, ...(keyTouched ? {} : { key: keyFromLabel(e.target.value) }) })} />
                                {err('label')}
                            </div>
                            <div className="grid gap-1.5">
                                <Label htmlFor="cfe-label-en">{t('customFields.settings.label_en')}</Label>
                                <Input id="cfe-label-en" value={d.label_en ?? ''} maxLength={80} onChange={(e) => set({ label_en: e.target.value })} />
                            </div>
                            <div className="grid gap-1.5">
                                <Label htmlFor="cfe-key">{t('customFields.settings.key')}</Label>
                                <Input id="cfe-key" value={d.key} disabled={editing} className="font-mono" maxLength={40}
                                    onChange={(e) => { setKeyTouched(true); set({ key: e.target.value.toLowerCase() }); }} />
                                <p className="text-xs text-muted-foreground">{editing ? t('customFields.settings.key_fixed') : t('customFields.settings.key_help')}</p>
                                {err('key')}
                            </div>
                            <div className="grid gap-1.5">
                                <Label htmlFor="cfe-type">{t('customFields.settings.type')}</Label>
                                <NativeSelect id="cfe-type" className="w-full" value={d.type} disabled={editing && usage > 0}
                                    onChange={(e) => set({ type: e.target.value as CustomFieldType, default: undefined, min: null, max: null })}>
                                    {FIELD_TYPES.map((ty) => <option key={ty} value={ty}>{t(`customFields.type.${ty}`)}</option>)}
                                </NativeSelect>
                                <p className="text-xs text-muted-foreground">{editing && usage > 0 ? t('customFields.settings.type_fixed', { n: usage }) : t(`customFields.type_help.${d.type}`)}</p>
                            </div>
                        </div>

                        {d.type === 'number' && (
                            <div className="grid gap-4 sm:grid-cols-2">
                                <div className="grid gap-1.5">
                                    <Label htmlFor="cfe-unit">{t('customFields.settings.unit')}</Label>
                                    <Input id="cfe-unit" value={d.unit ?? ''} maxLength={20} placeholder="kg, mm, °C, %" onChange={(e) => set({ unit: e.target.value })} />
                                </div>
                                <div className="grid gap-1.5">
                                    <Label htmlFor="cfe-dec">{t('customFields.settings.decimals')}</Label>
                                    <NativeSelect id="cfe-dec" className="w-full" value={d.decimals ?? ''} onChange={(e) => set({ decimals: e.target.value === '' ? null : Number(e.target.value) })}>
                                        <option value="">{t('customFields.settings.decimals_any')}</option>
                                        {[0, 1, 2, 3, 4, 5, 6].map((n) => <option key={n} value={n}>{n}</option>)}
                                    </NativeSelect>
                                </div>
                            </div>
                        )}
                        {bounds && (
                            <div className="grid gap-4 sm:grid-cols-2">
                                <div className="grid gap-1.5">
                                    <Label htmlFor="cfe-min">{t(`customFields.settings.min_${bounds}`)}</Label>
                                    <Input id="cfe-min" inputMode="decimal" value={d.min ?? ''} onChange={(e) => set({ min: num(e.target.value) })} />
                                </div>
                                <div className="grid gap-1.5">
                                    <Label htmlFor="cfe-max">{t(`customFields.settings.max_${bounds}`)}</Label>
                                    <Input id="cfe-max" inputMode="decimal" value={d.max ?? ''} onChange={(e) => set({ max: num(e.target.value) })} />
                                    {err('max')}
                                </div>
                            </div>
                        )}
                        {(d.type === 'text' || d.type === 'long_text') && (
                            <div className="grid gap-1.5">
                                <Label htmlFor="cfe-regex">{t('customFields.settings.regex')}</Label>
                                <Input id="cfe-regex" className="font-mono" value={d.regex ?? ''} maxLength={300} placeholder="[A-Z]{2}-\d{4}"
                                    onChange={(e) => set({ regex: e.target.value })} />
                                <p className="text-xs text-muted-foreground">{t('customFields.settings.regex_help')}</p>
                                {err('regex')}
                            </div>
                        )}
                        {(d.type === 'choice' || d.type === 'multi_choice') && (
                            <div className="grid gap-1.5">
                                <Label>{t('customFields.settings.options')}</Label>
                                <OptionListEditor options={d.options ?? []} onChange={(o) => set({ options: o })} lockedValues={usedValues} />
                                {err('options')}
                            </div>
                        )}
                        {d.type === 'link' && (
                            <div className="grid gap-1.5">
                                <Label htmlFor="cfe-link">{t('customFields.settings.link_entity')}</Label>
                                <NativeSelect id="cfe-link" className="w-full" value={d.link_entity ?? ''} disabled={editing && usage > 0}
                                    onChange={(e) => set({ link_entity: e.target.value as Draft['link_entity'] })}>
                                    <option value="">{t('customFields.choose')}</option>
                                    {linkTargets.map((e) => <option key={e.key} value={e.key}>{lang.startsWith('en') ? e.name.en : e.name.it}</option>)}
                                </NativeSelect>
                                {err('link_entity')}
                            </div>
                        )}

                        <div className="grid gap-4 sm:grid-cols-2">
                            <div className="flex items-start justify-between gap-3 rounded-md border p-3">
                                <div>
                                    <Label htmlFor="cfe-required">{t('customFields.settings.required')}</Label>
                                    <p className="text-xs text-muted-foreground">{t('customFields.settings.required_help')}</p>
                                </div>
                                <Switch id="cfe-required" checked={d.required} onCheckedChange={(v) => set({ required: v })} />
                            </div>
                            {d.type !== 'link' && (
                                <div className="grid content-start gap-1.5">
                                    <Label htmlFor="cfe-default">{t('customFields.settings.default')}</Label>
                                    <CustomFieldInput def={{ ...preview, required: false }} value={d.default} id="cfe-default" lang={lang} compact
                                        onChange={(v) => set({ default: v === '' ? null : v })} />
                                    <p className="text-xs text-muted-foreground">{t('customFields.settings.default_help')}</p>
                                    {err('default')}
                                </div>
                            )}
                        </div>

                        <div className="grid gap-4 sm:grid-cols-2">
                            <div className="grid gap-1.5">
                                <Label htmlFor="cfe-help">{t('customFields.settings.help')}</Label>
                                <Textarea id="cfe-help" rows={2} maxLength={500} value={d.help ?? ''} placeholder={t('customFields.settings.help_ph')}
                                    onChange={(e) => set({ help: e.target.value })} />
                            </div>
                            <div className="grid gap-1.5">
                                <Label htmlFor="cfe-help-en">{t('customFields.settings.help_en')}</Label>
                                <Textarea id="cfe-help-en" rows={2} maxLength={500} value={d.help_en ?? ''} onChange={(e) => set({ help_en: e.target.value })} />
                            </div>
                        </div>
                        <div className="grid gap-1.5 sm:w-1/2">
                            <Label htmlFor="cfe-section">{t('customFields.settings.section')}</Label>
                            <Input id="cfe-section" list="cfe-sections" value={d.section ?? ''} maxLength={60} placeholder={t('customFields.settings.section_ph')}
                                onChange={(e) => set({ section: e.target.value })} />
                            <datalist id="cfe-sections">{sections.map((s) => <option key={s} value={s} />)}</datalist>
                        </div>

                        <fieldset className="space-y-3 rounded-md border p-3">
                            <legend className="px-1 text-sm font-medium">{t('customFields.settings.access')}</legend>
                            <div className="grid gap-3 sm:grid-cols-2">
                                <div className="grid gap-1.5">
                                    <Label htmlFor="cfe-visible">{t('customFields.settings.visible')}</Label>
                                    <NativeSelect id="cfe-visible" className="w-full" value={d.visible_roles.length === 1 && d.visible_roles[0] === 'admin' ? 'admin' : 'all'}
                                        onChange={(e) => set(e.target.value === 'admin'
                                            ? { visible_roles: ['admin'], editable_roles: [] }
                                            : { visible_roles: [] })}>
                                        <option value="all">{t('customFields.settings.visible_all')}</option>
                                        <option value="admin">{t('customFields.settings.visible_admin')}</option>
                                    </NativeSelect>
                                </div>
                                <div className="grid gap-1.5">
                                    <Label htmlFor="cfe-editable">{t('customFields.settings.editable')}</Label>
                                    <NativeSelect id="cfe-editable" className="w-full" disabled={d.visible_roles.includes('admin') && !d.visible_roles.includes('user')}
                                        value={d.editable_roles.length === 0 ? 'default' : d.editable_roles.includes('user') ? 'user' : 'admin'}
                                        onChange={(e) => set({ editable_roles: e.target.value === 'default' ? [] : e.target.value === 'user' ? ['admin', 'user'] : ['admin'] })}>
                                        <option value="default">{operatorsDefault ? t('customFields.settings.editable_default_members') : t('customFields.settings.editable_default_admins')}</option>
                                        <option value="admin">{t('customFields.settings.editable_admin')}</option>
                                        <option value="user">{t('customFields.settings.editable_user')}</option>
                                    </NativeSelect>
                                </div>
                            </div>
                            {entity.states.length > 0 && (
                                <div className="space-y-1.5">
                                    <p className="text-sm">{t('customFields.settings.locked')}</p>
                                    <div className="flex flex-wrap gap-2" role="group" aria-label={t('customFields.settings.locked')}>
                                        {entity.states.map((s) => {
                                            const on = d.locked_states.includes(s.key);
                                            return (
                                                <button key={s.key} type="button" aria-pressed={on}
                                                    onClick={() => set({ locked_states: on ? d.locked_states.filter((x) => x !== s.key) : [...d.locked_states, s.key] })}
                                                    className={cn('h-8 rounded-full border px-3 text-sm', on ? 'border-primary bg-primary/10 font-medium' : 'text-muted-foreground hover:bg-muted')}>
                                                    {lang.startsWith('en') ? s.name.en : s.name.it}
                                                </button>
                                            );
                                        })}
                                    </div>
                                    <p className="text-xs text-muted-foreground">{t('customFields.settings.locked_help')}</p>
                                </div>
                            )}
                        </fieldset>

                        {editing && (
                            <div className="space-y-2">
                                <Button type="button" variant="ghost" size="sm" className="gap-1 px-0" onClick={() => setShowHistory((v) => !v)} aria-expanded={showHistory}>
                                    <History className="size-4" aria-hidden /> {t('customFields.settings.history', { n: field?.version })}
                                </Button>
                                {showHistory && (
                                    <ol className="space-y-1 border-l pl-3 text-xs text-muted-foreground">
                                        {(history.data ?? []).map((v) => (
                                            <li key={v.version}>
                                                <span className="font-medium text-foreground">v{v.version}</span> · {t(`customFields.settings.action.${v.action}`)} ·{' '}
                                                {v.snapshot.label} · {v.changed_by || '—'} · {new Date(v.changed_at).toLocaleString()}
                                            </li>
                                        ))}
                                    </ol>
                                )}
                            </div>
                        )}
                    </div>

                    <aside className="space-y-3 rounded-lg border bg-muted/30 p-4 lg:sticky lg:top-0 lg:self-start" aria-label={t('customFields.settings.preview')}>
                        <div className="flex items-center justify-between gap-2">
                            <h3 className="text-sm font-semibold">{t('customFields.settings.preview')}</h3>
                            <NativeSelect aria-label={t('customFields.settings.preview_as')} value={previewRole}
                                onChange={(e) => setPreviewRole(e.target.value as CustomRole)}>
                                <option value="admin">{t('customFields.settings.as_admin')}</option>
                                <option value="user">{t('customFields.settings.as_user')}</option>
                            </NativeSelect>
                        </div>
                        <p className="text-xs text-muted-foreground">{t('customFields.settings.preview_help')}</p>
                        <div className="rounded-md border bg-background p-3" data-testid="field-preview">
                            {previewRole === 'user' && preview.visible_roles.length === 1 && preview.visible_roles[0] === 'admin' ? (
                                <p className="text-sm text-muted-foreground">{t('customFields.settings.hidden_for_user')}</p>
                            ) : (
                                <CustomFieldsForm defs={[preview]} values={previewValue} idPrefix="cfe-preview" role={previewRole} lang={lang} columns={1}
                                    onChange={(k, v) => setPreviewValue({ [k]: v })} errors={fieldErrorsPreview} />
                            )}
                        </div>
                        <dl className="space-y-1 text-xs text-muted-foreground">
                            <div><dt className="inline">{t('customFields.settings.where')}: </dt><dd className="inline">{lang.startsWith('en') ? entity.description.en : entity.description.it}</dd></div>
                            {d.key && <div><dt className="inline">API: </dt><dd className="inline font-mono">custom.{d.key}</dd></div>}
                        </dl>

                    </aside>
                </div>
                <DialogFooter className="gap-2">
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button onClick={submit} disabled={save.isPending}>{save.isPending ? t('customFields.saving') : editing ? t('common.save') : t('customFields.settings.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
