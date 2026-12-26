import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { RotateCcw } from '@/components/icons';
import type { FddRule, FddRuleInstance } from '@/api/buildings';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { effectiveParams, paramOverrides, persistenceParts } from '@/lib/fddParams';
import { numberError, numberOrNull, numberText, readNumber } from '@/lib/numbers';
import { NativeSelect } from '@/components/ui/native-select';

export interface FddRuleSettings { enabled: boolean; severity: string; for_s: number; params: Record<string, number> }

/**
 * One FDD rule on one unit, as a form: on/off, how serious, how long the
 * condition must last, and each threshold with its unit and the library's
 * default beside it. Who prefers it writes the parameters as JSON.
 */
export default function FddRuleDialog({ rule, def, canEdit, saving, onSave, onClose }: {
    rule: FddRuleInstance;
    def?: FddRule;
    canEdit: boolean;
    saving?: boolean;
    onSave: (s: FddRuleSettings) => void;
    onClose: () => void;
}) {
    const { t, i18n } = useTranslation();
    const en = i18n.language.startsWith('en');
    const defs = def?.params ?? [];
    const [enabled, setEnabled] = useState(rule.enabled);
    const [severity, setSeverity] = useState(rule.severity || def?.severity || 'warning');
    const p0 = persistenceParts(rule.for_s);
    const [forValue, setForValue] = useState(numberText(p0.value));
    const [forUnit, setForUnit] = useState<'s' | 'min'>(p0.unit);
    // Over what the rule uses now: its thresholds are known only when the library has come.
    const [typed, setTyped] = useState<Record<string, string>>({});
    const values: Record<string, string> = { ...Object.fromEntries(Object.entries(effectiveParams(defs, rule.params)).map(([k, v]) => [k, numberText(v)])), ...typed };
    const [advanced, setAdvanced] = useState(false);
    const [json, setJson] = useState('');
    const [jsonError, setJsonError] = useState('');
    const fmt = (v: number) => v.toLocaleString(i18n.language);
    const forS = Math.max(0, Math.round((numberOrNull(forValue) ?? 0) * (forUnit === 'min' ? 60 : 1)));
    const wrong = !!numberError(t, forValue) || (!advanced && defs.some((d) => numberError(t, values[d.key])));

    const save = () => {
        let params = paramOverrides(defs, values);
        if (advanced) {
            try {
                params = JSON.parse(json || '{}') as Record<string, number>;
            } catch (e) {
                setJsonError(e instanceof Error ? e.message : String(e));
                return;
            }
        }
        onSave({ enabled, severity, for_s: forS, params });
    };

    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{en ? rule.name_en : rule.name_it}</DialogTitle>
                    {def && <DialogDescription>{en ? def.description_en : def.description_it}</DialogDescription>}
                </DialogHeader>
                <fieldset disabled={!canEdit} className="grid gap-5">
                    <label className="flex items-center gap-3 text-sm"><Switch checked={enabled} onCheckedChange={setEnabled} /> {t('vx.fdd.rule_enabled')}</label>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('bld.fdd.severity')} htmlFor="fdd-sev">
                            <NativeSelect id="fdd-sev" className="w-full" value={severity} onChange={(e) => setSeverity(e.target.value)}>
                                {['info', 'warning', 'critical'].map((s) => <option key={s} value={s}>{t(`bld.severity.${s}`, { defaultValue: s })}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('vx.fdd.persistence')} htmlFor="fdd-for" error={numberError(t, forValue)} hint={t('vx.fdd.persistence_hint', {
                            def: def ? persistenceParts(def.for_s).value : '–', unit: def ? t(persistenceParts(def.for_s).unit === 'min' ? 'vx.fdd.minutes' : 'vx.fdd.seconds') : '',
                        })}>
                            <div className="grid grid-cols-[minmax(0,1fr)_5.5rem] gap-2">
                                <Input id="fdd-for" inputMode="decimal" value={forValue} onChange={(e) => setForValue(e.target.value)} />
                                <NativeSelect className="w-full" value={forUnit} aria-label={t('vx.fdd.time_unit')} onChange={(e) => setForUnit(e.target.value as 's' | 'min')}>
                                    <option value="s">{t('vx.fdd.seconds')}</option>
                                    <option value="min">{t('vx.fdd.minutes')}</option>
                                </NativeSelect>
                            </div>
                        </Field>
                    </div>

                    <section className="space-y-3 border-t pt-4">
                        <div className="flex min-h-8 items-center justify-between gap-4">
                            <h3 className="font-semibold">{t('vx.fdd.thresholds')}</h3>
                            {defs.length > 0 && (
                                <Button type="button" variant="ghost" size="sm" onClick={() => {
                                    if (!advanced) setJson(JSON.stringify(paramOverrides(defs, values), null, 2));
                                    setJsonError('');
                                    setAdvanced(!advanced);
                                }}>{advanced ? t('vx.show_form') : t('vx.fdd.as_json')}</Button>
                            )}
                        </div>
                        {defs.length === 0 && <p className="text-sm text-muted-foreground">{t('vx.fdd.no_params')}</p>}
                        {advanced ? (
                            <Field label="JSON" htmlFor="fdd-json" hint={t('vx.fdd.json_hint')} error={jsonError && t('vx.json_invalid', { error: jsonError })}>
                                <Textarea id="fdd-json" rows={6} className="font-mono text-xs" value={json} onChange={(e) => { setJson(e.target.value); setJsonError(''); }} />
                            </Field>
                        ) : defs.map((d) => {
                            const changed = values[d.key] !== '' && readNumber(values[d.key]) !== d.default;
                            return (
                                <Field key={d.key} label={en ? d.en : d.it} htmlFor={`fdd-p-${d.key}`} error={numberError(t, values[d.key])}>
                                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                                        <div className="relative w-36">
                                            <Input id={`fdd-p-${d.key}`} inputMode="decimal" className="pr-14" value={values[d.key]}
                                                onChange={(e) => setTyped({ ...typed, [d.key]: e.target.value })} />
                                            {d.unit && <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-sm text-muted-foreground">{d.unit}</span>}
                                        </div>
                                        <span className="text-xs text-muted-foreground">{t('vx.fdd.default', { value: fmt(d.default), unit: d.unit })}</span>
                                        {changed && canEdit && (
                                            <IconButton size="sm" icon={RotateCcw} label={t('vx.fdd.reset', { name: en ? d.en : d.it })}
                                                onClick={() => setTyped({ ...typed, [d.key]: numberText(d.default) })} />
                                        )}
                                    </div>
                                </Field>
                            );
                        })}
                    </section>
                    {def && (
                        <section className="space-y-1 border-t pt-4 text-sm">
                            <h3 className="font-semibold">{t('bld.fdd.action')}</h3>
                            <p>{en ? def.action_en : def.action_it}</p>
                        </section>
                    )}
                </fieldset>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{canEdit ? t('common.cancel') : t('common.close')}</Button>
                    {canEdit && <Button onClick={save} disabled={saving || wrong}>{t('common.save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
